// Package financevault owns the single-user, mobile-only Notes ledger.
// The public web inbox, search and journal services have no access to its volumes.
package financevault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
)

const (
	MaxLedger = 8 << 20
	maxEvents = 10000
	maxFile   = 12 << 20
	format    = "notes-finance-v1"
)

var (
	ErrConflict = errors.New("finance conflict")
	ErrInvalid  = errors.New("invalid finance data")
	ErrFull     = errors.New("finance capacity reached")
	errStorage  = errors.New("finance storage unavailable")
	eventID     = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)
	currency    = regexp.MustCompile(`^[A-Z]{3}$`)
)

// Event is a preliminary observation. It is not a posted transaction.
type Event struct {
	ID       string `json:"id"`
	Bank     string `json:"bank"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	At       int64  `json:"at"`
}

func (e Event) valid() bool {
	switch e.Bank {
	case "tbank", "alfa", "yandex", "ozon", "wb":
	default:
		return false
	}
	return eventID.MatchString(e.ID) && currency.MatchString(e.Currency) &&
		e.Amount != 0 && e.Amount >= -999999999999999 && e.Amount <= 999999999999999 &&
		e.At > 0 && e.At < 253402300800
}

type Snapshot struct {
	Revision int64           `json:"revision"`
	Ledger   json.RawMessage `json:"ledger"`
	Events   []Event         `json:"events"`
}

// Vault has a single process owner and serializes all read-modify-write cycles.
type Vault struct {
	mu   sync.Mutex
	lock *os.File
	file string
	aead cipher.AEAD
}

// Open initializes a fresh pair of private volumes. Existing state without its
// key (or vice versa) requires explicit restoration, never silent rekeying.
func Open(dataDir, keyDir string) (*Vault, error) {
	data, err := os.Stat(dataDir)
	if err != nil {
		return nil, err
	}
	keys, err := os.Stat(keyDir)
	if err != nil {
		return nil, err
	}
	if os.SameFile(data, keys) || !keys.IsDir() || !data.IsDir() {
		return nil, errStorage
	}
	lock, err := os.OpenFile(filepath.Join(dataDir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	v := &Vault{lock: lock, file: filepath.Join(dataDir, "ledger.bin")}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		err = v.init(filepath.Join(keyDir, "ledger.key"))
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return v, nil
}

func (v *Vault) Close() error { return v.lock.Close() }

func (v *Vault) init(keyPath string) error {
	key, keyErr := os.ReadFile(keyPath)
	_, dataErr := os.Stat(v.file)
	fresh := errors.Is(keyErr, os.ErrNotExist) && errors.Is(dataErr, os.ErrNotExist)
	if fresh {
		key = make([]byte, 32)
		rand.Read(key)
		if err := writePrivate(keyPath, key); err != nil {
			return err
		}
	} else if keyErr != nil || dataErr != nil || len(key) != 32 {
		return errStorage
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return err
	}
	v.aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return err
	}
	if fresh {
		return v.save(Snapshot{Events: []Event{}})
	}
	_, err = v.read()
	return err
}

func (v *Vault) Snapshot() (Snapshot, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.read()
}

func (v *Vault) Replace(revision int64, ledger json.RawMessage) (Snapshot, error) {
	if len(ledger) > MaxLedger {
		return Snapshot{}, ErrFull
	}
	if len(ledger) == 0 || ledger[0] != '{' || !json.Valid(ledger) {
		return Snapshot{}, ErrInvalid
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	state, err := v.read()
	if err != nil {
		return Snapshot{}, err
	}
	if revision != state.Revision {
		return Snapshot{}, ErrConflict
	}
	state.Revision++
	state.Ledger = ledger
	return state, v.save(state)
}

// Append leaves the ledger revision untouched. Replace always rereads and
// retains all observations, even those received since the client's last GET.
func (v *Vault) Append(e Event) error {
	if !e.valid() {
		return ErrInvalid
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	state, err := v.read()
	if err != nil {
		return err
	}
	for _, old := range state.Events {
		if old.ID == e.ID {
			if old == e {
				return nil
			}
			return ErrConflict
		}
	}
	if len(state.Events) >= maxEvents {
		return ErrFull
	}
	state.Events = append(state.Events, e)
	return v.save(state)
}

func (v *Vault) read() (Snapshot, error) {
	f, err := os.Open(v.file)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile {
		return Snapshot{}, errStorage
	}
	plain, err := v.aead.Open(data[:0], nil, data, []byte(format))
	if err != nil {
		return Snapshot{}, errStorage
	}
	var state Snapshot
	err = json.Unmarshal(plain, &state)
	clear(plain)
	return state, err
}

func (v *Vault) save(state Snapshot) error {
	plain, err := json.Marshal(state)
	if err != nil {
		return errStorage
	}
	if len(plain)+v.aead.Overhead() > maxFile {
		return ErrFull
	}
	ciphertext := v.aead.Seal(nil, nil, plain, []byte(format))
	clear(plain)
	return writePrivate(v.file, ciphertext)
}

func writePrivate(path string, data []byte) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp, err := os.CreateTemp(dir.Name(), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return dir.Sync()
}
