// This file reads what the reports are made from: the charging sessions and the installations of the CSMS database. They
// don't identify the drivers, but an operator's name can be a person's.

package csms

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// sessionsPage is how many sessions are asked at once. Each page takes the CSMS a moment in which it doesn't attend the
// stations, so they are small.
const sessionsPage = 500

// Session is a charging session as GET /api/sessions serves it. Energies are in Wh.
//
// ! Wire contract: neos-ocpp builds it in local_database/reports.py (list_sessions).
type Session struct {
	TransactionID int64   `json:"transaction_id"`
	StartedAt     string  `json:"started_at"` // ISO 8601 with offset: when the CSMS stored the session
	PoolCode      int     `json:"pool_code"`
	StationName   string  `json:"station_name"`
	ConnectorID   int     `json:"connector_id"`
	Step          string  `json:"step"`        // STARTED, INPROGRESS, FINISHED or COMPLETED
	StopMotive    *string `json:"stop_motive"` // Null when the station ended it, or it isn't known
	Energy        int64   `json:"energy"`
	EnergyOffPeak int64   `json:"energy_off_peak"`
	EnergyFlat    int64   `json:"energy_flat"`
	EnergyPeak    int64   `json:"energy_peak"`
	Cost          string  `json:"cost"` // €, as text. Computed for every session, also the ones no one pays
	WithPayment   bool    `json:"with_payment"`
	KnownCard     bool    `json:"known_card"` // Started with an RFID card registered in the pool
}

// Installation is a pool with its stations, connected or not, as GET /api/installations serves it.
//
// ! Wire contract: neos-ocpp builds it in local_database/reports.py (list_installations).
type Installation struct {
	PoolCode     int                `json:"pool_code"`
	Description  *string            `json:"description"`
	OperatorName *string            `json:"operator_name"`
	FreeMode     bool               `json:"free_mode"` // Now: it isn't known when it changed
	Stations     []InstalledStation `json:"stations"`
}

// InstalledStation is a station of an installation.
type InstalledStation struct {
	StationName string  `json:"station_name"`
	Setup       string  `json:"setup"`
	Vendor      *string `json:"vendor"`
	Model       *string `json:"model"`
	LastBootAt  *string `json:"last_boot_at"` // ISO 8601; null when it never connected
}

// Sessions returns every session by transaction id, all of them from the same CSMS, with the failures of the ones asked
// before it.
func (c *Client) Sessions(ctx context.Context) ([]Session, []Failure, error) {
	return fromAny(ctx, c, func(ctx context.Context, base string) ([]Session, error) {
		var sessions []Session
		for after := int64(0); ; {
			var page struct {
				Sessions []Session `json:"sessions"`
				More     *bool     `json:"more"`
			}
			params := url.Values{"after": {strconv.FormatInt(after, 10)}, "limit": {strconv.Itoa(sessionsPage)}}
			if err := c.get(ctx, base+"/api/sessions?"+params.Encode(), &page); err != nil {
				return nil, err
			}
			if page.More == nil {
				return nil, errors.New("the answer isn't a page of sessions")
			}
			sessions = append(sessions, page.Sessions...)
			if !*page.More || len(page.Sessions) == 0 {
				return sessions, nil
			}
			last := page.Sessions[len(page.Sessions)-1].TransactionID
			if last <= after {
				return nil, fmt.Errorf("the page after session %d ends with %d", after, last)
			}
			after = last
		}
	})
}

// Installations returns every installation with its stations, and the failures of the CSMS that didn't answer.
func (c *Client) Installations(ctx context.Context) ([]Installation, []Failure, error) {
	return fromAny(ctx, c, func(ctx context.Context, base string) ([]Installation, error) {
		var answer struct {
			Installations []Installation `json:"installations"`
		}
		if err := c.get(ctx, base+"/api/installations", &answer); err != nil {
			return nil, err
		}
		if answer.Installations == nil {
			return nil, errors.New("the answer has no installations")
		}
		return answer.Installations, nil
	})
}

// AllPayments returns every payment created in [since, until), however many they are: a range with more than a CSMS
// serves at once is asked in halves. The failures are those of the CSMS that didn't answer the whole range.
func (c *Client) AllPayments(ctx context.Context, since, until time.Time) ([]Payment, []Failure, error) {
	const limit = 2000 // The most the CSMS serves
	result, err := c.Payments(ctx, PaymentsQuery{Since: since, Until: until, Limit: limit})
	if err != nil {
		return nil, nil, err
	}
	if !result.Truncated {
		return result.Payments, result.Failures, nil
	}
	middle := since.Add(until.Sub(since) / 2).Truncate(time.Second)
	if !middle.After(since) {
		return nil, nil, fmt.Errorf("more than %d payments from %v to %v", limit, since, until)
	}
	older, _, err := c.AllPayments(ctx, since, middle)
	if err != nil {
		return nil, nil, err
	}
	newer, _, err := c.AllPayments(ctx, middle, until)
	if err != nil {
		return nil, nil, err
	}
	return append(newer, older...), result.Failures, nil
}

// fromAny returns the first answer of the CSMS, asked in order as they share one database, and the failures of the ones
// asked before.
func fromAny[T any](ctx context.Context, c *Client, ask func(ctx context.Context, base string) (T, error)) (T, []Failure, error) {
	var none T
	if !c.Configured() {
		return none, nil, ErrNotConfigured
	}
	var failures []Failure
	var errs []error
	for _, base := range c.urls {
		answer, err := ask(ctx, base)
		if err == nil {
			return answer, failures, nil
		}
		failures = append(failures, Failure{Source: base, Err: err})
		errs = append(errs, fmt.Errorf("%s: %w", base, err))
		if ctx.Err() != nil {
			break
		}
	}
	return none, nil, errors.Join(errs...)
}
