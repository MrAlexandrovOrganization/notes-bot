package diaryreview

import (
	"slices"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"notes-bot/internal/diarytext"
	"notes-bot/internal/personcard"
)

// A managed file carries its own immutable ID. A legacy file gets a local ID,
// never injected into the user's Markdown.
type identity struct {
	ID, Name, Revision string
	Embedded           bool
	Previous           []string
}

func personKey(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }

// Keep ambiguous spellings occupied. They must neither identify someone nor
// cause a third card to be created.
type candidates map[string]string

func (c candidates) claim(key, id string) {
	if key == "" {
		return
	}
	if prior, ok := c[key]; ok && prior != id {
		id = ""
	}
	c[key] = id
}

type catalog struct {
	live           map[string]identity
	exact, aliases candidates
	names          []string
}

func (c *catalog) find(label string) (string, bool) {
	key := personKey(label)
	id, ok := c.exact[key]
	if !ok {
		id, ok = c.aliases[key]
	}
	return id, ok
}

func (c *catalog) add(p identity, aliases []string) {
	c.live[p.ID] = p
	c.exact.claim(personKey(p.Name), p.ID)
	for _, alias := range p.Previous {
		c.aliases.claim(personKey(alias), p.ID)
	}
	for _, alias := range aliases {
		c.aliases.claim(personKey(alias), p.ID)
	}
}

// Never infer identity just because one file disappeared and another appeared.
// A legacy rename must preserve a unique non-template body, or explicitly
// retain the old name in aliases. A UUID always wins over a filename.
func reconcile(cards []personcard.Card, old map[string]identity) catalog {
	c := catalog{live: map[string]identity{}, exact: candidates{}, aliases: candidates{}}
	legacyName, legacyRev := candidates{}, candidates{}
	for id, p := range old {
		if !p.Embedded {
			legacyName.claim(personKey(p.Name), id)
			legacyRev.claim(p.Revision, id)
		}
	}
	counts := map[string]int{}
	ids := map[string]int{}
	names := map[string]int{}
	aliasCount := map[string]int{}
	for _, f := range cards {
		ids[f.ID]++
		counts[f.Revision]++
		names[personKey(f.Name)]++
		for _, a := range f.Aliases {
			aliasCount[personKey(a)]++
		}
		c.names = append(c.names, f.Name)
	}
	// One old identity cannot be inherited by two files, even if a
	// fingerprint points at one and an alias points at the other.
	assigned := make([]string, len(cards))
	for i, f := range cards {
		key := personKey(f.Name)
		if names[key] > 1 {
			// A repeated label cannot identify a person, but an explicit,
			// unique card UUID still can. Never mint an ID for an ambiguous file.
			c.exact.claim(key, "")
			if f.ID == "" {
				continue
			}
		}
		if f.ID != "" && ids[f.ID] > 1 {
			c.exact.claim(key, "")
			continue
		}
		id := f.ID
		if id == "" {
			id = legacyName[key]
			if id == "" {
				choices := candidates{}
				if prior := legacyRev[f.Revision]; prior != "" && counts[f.Revision] == 1 && names[personKey(old[prior].Name)] == 0 {
					choices.claim("prior", prior)
				}
				for _, a := range f.Aliases {
					k := personKey(a)
					if prior := legacyName[k]; prior != "" && names[k] == 0 && aliasCount[k] == 1 {
						choices.claim("prior", prior)
					}
				}
				id = choices["prior"]
			}
			if id == "" {
				id = uuid.NewString()
			}
		}
		assigned[i] = id
		if f.ID == "" {
			ids[id]++
		}
	}
	for i, id := range assigned {
		if id == "" {
			continue
		}
		f := cards[i]
		if ids[id] > 1 {
			c.exact.claim(personKey(f.Name), "")
			continue
		}
		p := old[id]
		if p.Name != "" && p.Name != f.Name && !slices.Contains(p.Previous, p.Name) {
			p.Previous = append(slices.Clone(p.Previous), p.Name)
		}
		p.ID, p.Name, p.Revision, p.Embedded = id, f.Name, f.Revision, f.ID != ""
		c.add(p, f.Aliases)
	}
	for id, p := range old {
		if _, ok := c.live[id]; !ok {
			// A temporarily missing (or deleted) card is not a request to recreate it.
			c.aliases.claim(personKey(p.Name), "")
			for _, a := range p.Previous {
				c.aliases.claim(personKey(a), "")
			}
		}
	}
	return c
}

type PersonLink struct {
	Key      string `json:"key"`
	Ordinal  int    `json:"ordinal"`
	PersonID string `json:"person_id,omitempty"`
	Name     string `json:"name"`
}
type Rename struct {
	PersonLink
	To string
}
type People struct {
	Pending bool
	Names   []string
	IDs     map[string]string
	// Multiple stable IDs may share one display name. IDs remains the
	// unambiguous lookup used by older, name-only clients.
	Identities map[string][]string `json:"-"`
	Aliases    map[string]string
	Changes    []Rename
	values     map[string]map[int]string
}

type PersonChoice struct {
	ID, Name string
}

func (p People) Choices(identities bool) []PersonChoice {
	out := make([]PersonChoice, 0, len(p.Names))
	for _, name := range p.Names {
		if ids := p.Identities[name]; identities && len(ids) != 0 {
			for _, id := range ids {
				out = append(out, PersonChoice{ID: id, Name: name})
			}
		} else {
			out = append(out, PersonChoice{ID: p.IDs[name], Name: name})
		}
	}
	return out
}

func (p People) Display(key string, labels []string) []string {
	result := slices.Clone(labels)
	for i, name := range p.values[key] {
		if i < len(result) {
			result[i] = name
		}
	}
	// Preserve both original labels on a collision rather than lose an answer
	// or ship a duplicate selection that the installed app cannot open.
	for i, s := range result {
		for _, other := range result[:i] {
			if strings.EqualFold(norm.NFC.String(s), norm.NFC.String(other)) {
				return labels
			}
		}
	}
	return result
}
func (c *catalog) directory() People {
	p := People{Names: diarytext.Directory(c.names), Aliases: map[string]string{}, values: map[string]map[int]string{}}
	p.IDs = make(map[string]string, len(p.Names))
	p.Identities = make(map[string][]string, len(c.live))
	for id, card := range c.live {
		name := norm.NFC.String(strings.TrimSpace(card.Name))
		p.Identities[name] = append(p.Identities[name], id)
	}
	for _, name := range p.Names {
		p.IDs[name] = c.exact[personKey(name)]
		slices.Sort(p.Identities[name])
	}
	for alias, id := range c.aliases {
		if _, current := c.exact[alias]; !current && id != "" {
			p.Aliases[alias] = c.live[id].Name
		}
	}
	return p
}
