// Package reports makes the figures of the summary pages: how much each installation is used, and what is collected. It
// reads the sessions, payments and installations from the CSMS, keeps them in memory for a while, and decides what
// counts (charges.go) and how it adds up (summary.go).
package reports

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

const (
	freshFor    = 10 * time.Minute // The data is read again when it is older and someone asks
	retryAfter  = time.Minute      // After a failed read, the last data is served for this long before trying again
	failFor     = 15 * time.Second // The same without any data: the error is
	loadTimeout = time.Minute
)

// firstPayment is before any payment of the CSMS database.
var firstPayment = time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)

// Source is where the data comes from (the CSMS client).
type Source interface {
	Sessions(ctx context.Context) ([]csms.Session, []csms.Failure, error)
	Installations(ctx context.Context) ([]csms.Installation, []csms.Failure, error)
	AllPayments(ctx context.Context, since, until time.Time) ([]csms.Payment, []csms.Failure, error)
}

// Data is what the reports are made from, read at once.
type Data struct {
	Charges       []Charge // By transaction id
	Payments      []Payment
	Installations []csms.Installation
	ReadAt        time.Time
	Stale         bool // The last read failed: this is older than it should
}

// Loader reads the data and keeps it.
type Loader struct {
	source   Source
	testPool int // Left out of everything (0: none)
	location *time.Location
	log      *slog.Logger
	now      func() time.Time

	reads singleflight.Group

	mu       sync.Mutex
	data     *Data
	failure  error // Of the last read; nil when it went well
	failedAt time.Time
}

// NewLoader creates a loader. The days are those of location, and the pool testPool is left out.
func NewLoader(source Source, testPool int, location *time.Location, log *slog.Logger) *Loader {
	return &Loader{source: source, testPool: testPool, location: location, log: log, now: time.Now}
}

// Data returns the data, read again when it is over 10 minutes old. When it can't be read, it returns the last one
// marked as stale, or the error when there is none.
func (l *Loader) Data(ctx context.Context) (Data, error) {
	now := l.now()
	l.mu.Lock()
	kept, failure, failedAt := l.data, l.failure, l.failedAt
	l.mu.Unlock()
	if kept != nil {
		if now.Sub(kept.ReadAt) < freshFor {
			return *kept, nil
		}
		if now.Sub(failedAt) < retryAfter {
			return stale(kept), nil
		}
	} else if failure != nil && now.Sub(failedAt) < failFor {
		return Data{}, failure
	}

	// One read for everyone who asks meanwhile, which goes on if the first of them leaves
	answer := l.reads.DoChan("data", func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		defer cancel()
		data, err := l.read(readCtx)
		l.mu.Lock()
		defer l.mu.Unlock()
		if err != nil {
			l.failure, l.failedAt = err, l.now()
			l.log.Error("Reports: reading the data of the CSMS failed", "error", err)
			return nil, err
		}
		l.data, l.failure = data, nil
		l.log.Info("Reports: data read", "sessions", len(data.Charges), "payments", len(data.Payments), "seconds", l.now().Sub(now).Seconds())
		return data, nil
	})
	select {
	case <-ctx.Done():
		return Data{}, ctx.Err()
	case result := <-answer:
		if result.Err != nil {
			if kept != nil {
				return stale(kept), nil
			}
			return Data{}, result.Err
		}
		return *result.Val.(*Data), nil
	}
}

func stale(d *Data) Data {
	old := *d
	old.Stale = true
	return old
}

func (l *Loader) read(ctx context.Context) (*Data, error) {
	now := l.now()
	installations, failures, err := l.source.Installations(ctx)
	if err != nil {
		return nil, fmt.Errorf("installations: %w", err)
	}
	l.warn("installations", failures)
	sessions, failures, err := l.source.Sessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("sessions: %w", err)
	}
	l.warn("sessions", failures)
	payments, failures, err := l.source.AllPayments(ctx, firstPayment, now.Add(time.Hour))
	if err != nil {
		return nil, fmt.Errorf("payments: %w", err)
	}

	l.warn("payments", failures)

	data := &Data{ReadAt: now}
	free := map[int]bool{}
	for _, installation := range installations {
		if installation.PoolCode == l.testPool {
			continue
		}
		free[installation.PoolCode] = installation.FreeMode
		data.Installations = append(data.Installations, installation)
	}
	if data.Charges, data.Payments, err = l.classify(sessions, payments, free, now); err != nil {
		return nil, err
	}
	return data, nil
}

// warn logs the CSMS that didn't answer when another one did: a wrong name or port, or an old version, which would go
// unnoticed.
func (l *Loader) warn(what string, failures []csms.Failure) {
	for _, f := range failures {
		l.log.Warn("Reports: a CSMS didn't answer, another one did", "data", what, "csms", f.Source, "error", f.Err)
	}
}
