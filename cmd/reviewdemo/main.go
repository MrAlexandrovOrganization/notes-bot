// Command reviewdemo runs a loopback-only synthetic Notes session or an explicit diary pilot.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	review "notes-bot/internal/reviewdemo"
)

const addr = "127.0.0.1:18764"

func main() {
	path := flag.String("state", "", "optional demo snapshot file")
	diary := flag.Bool("diary", false, "private read-only diary pilot on "+diaryAddr)
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *diary {
		if *path != "" {
			log.Fatal("separate diary state required")
		}
		if err := runPilot(ctx); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("diary pilot unavailable: check private directory, key, SSH and sample")
		}
		return
	}
	token, pilot := os.Getenv("REVIEW_DEMO_TOKEN"), os.Getenv("REVIEW_PILOT_TOKEN")
	if len(token) < 24 || (pilot != "" && (len(pilot) < 24 || pilot == token)) {
		log.Fatal("invalid demo credentials")
	}
	q, err := review.New(*path, time.Now)
	if err != nil || review.Seed(q) != nil {
		log.Fatal("cannot load demo snapshot")
	}
	srv := &http.Server{Addr: addr, Handler: handler(q, token, pilot), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = srv.Close()
				return
			case <-ticker.C:
				if q.Tick() != nil {
					log.Print("cannot save demo delivery")
				}
			}
		}
	}()
	log.Print("Notes demo http://" + addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
