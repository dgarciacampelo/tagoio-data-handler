// This file decides what each session is: a charge that counts, an attempt without energy, or a row to review.

package reports

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

// Kind is how a charge was started, which says who may pay it.
type Kind string

const (
	KindFree    Kind = "free"    // Of an installation in free mode now
	KindPayment Kind = "payment" // Paid by card from the QR page or a payment terminal
	KindCard    Kind = "card"    // RFID card of the installation. Whoever runs it settles with its users
	KindOther   Kind = "other"   // None of them is known: e.g. a card that was deleted
)

// Issue is why a row is to be reviewed.
type Issue string

const (
	IssueEnergyHigh     Issue = "energy_high"     // More energy than a car takes: a wrong meter reading. It doesn't count
	IssueEnergyNegative Issue = "energy_negative" // The meter went backwards. It doesn't count
	IssueUnfinished     Issue = "unfinished"      // It never ended in the CSMS. It doesn't count
	IssueCostHigh       Issue = "cost_high"       // Far more cost than its energy is worth. It counts, without its value
	IssueCostLow        Issue = "cost_low"        // Energy stored with hardly any cost. It counts, and its value is too low
	IssueNotCollected   Issue = "not_collected"   // Charged with a payment that was never captured. It counts
	IssueCollectedShort Issue = "collected_short" // Captured for less than its value. It counts
)

const (
	// maxEnergy is the most energy a charge can have, in Wh: cars' batteries hold less.
	maxEnergy = 100_000
	// maxPrice is the most a kWh can cost, in €: several times the usual rates.
	maxPrice = 2.0
	// minPrice is the least a kWh can cost, in €, from minPriced Wh: under any rate in use. Free installations have none.
	minPrice  = 0.15
	minPriced = 1000
	// bandSlack is how much the energy of the tariff bands can exceed the charge's, in Wh, by rounding.
	bandSlack = 50
	// unfinishedAfter is how long a session can be open before it is taken as never ended.
	unfinishedAfter = 48 * time.Hour
	// settledAfter is how long a payment can take to be captured: the CSMS gives up after 6 days.
	settledAfter = 7 * 24 * time.Hour
	// minCollectable is the least a charge must be worth to miss its payment, in cents.
	minCollectable = 50
)

const (
	stepCompleted     = "COMPLETED"
	paymentCommitted  = "COMMITTED"
	paymentCategoryOK = "LIVE" // TEST payments move no money
)

// Charge is a charging session as the reports see it. Energies are in Wh and money in cents, VAT included.
type Charge struct {
	TransactionID int64
	Start         time.Time // In the time zone of the reports
	PoolCode      int
	StationName   string
	ConnectorID   int
	Kind          Kind
	StopMotive    string // "" when the station ended it, or it isn't known
	Energy        int64
	EnergyOffPeak int64
	EnergyFlat    int64
	EnergyPeak    int64
	Value         int64 // What it costs at the installation's rates, whoever pays it: not an income
	Collected     int64 // Captured by card
	Counts        bool  // In the totals of charges, energy and value
	Attempt       bool  // It ended without energy
	Issues        []Issue
}

// Payment is money captured by card, dated by the charge it pays.
type Payment struct {
	PoolCode    int
	StationName string
	At          time.Time
	Amount      int64 // Cents, VAT included
}

// classify turns the sessions and payments of the CSMS into charges and captured payments, without the test pool's.
func (l *Loader) classify(sessions []csms.Session, payments []csms.Payment, free map[int]bool, now time.Time) ([]Charge, []Payment, error) {
	captured, paid := map[int64]int64{}, map[int64]bool{} // By transaction id
	for _, p := range payments {
		if p.TransactionID == nil {
			continue
		}
		paid[*p.TransactionID] = true
		if isCaptured(p) {
			captured[*p.TransactionID] += int64(*p.Amount)
		}
	}

	charges := make([]Charge, 0, len(sessions))
	starts := make(map[int64]time.Time, len(sessions))
	for _, s := range sessions {
		if s.PoolCode == l.testPool {
			continue
		}
		start, err := time.Parse(time.RFC3339Nano, s.StartedAt)
		if err != nil {
			return nil, nil, fmt.Errorf("start of session %d: %w", s.TransactionID, err)
		}
		cost, err := strconv.ParseFloat(s.Cost, 64)
		if err != nil || math.IsNaN(cost) || math.IsInf(cost, 0) {
			return nil, nil, fmt.Errorf("cost of session %d: %q isn't a number", s.TransactionID, s.Cost)
		}
		c := Charge{
			TransactionID: s.TransactionID, Start: start.In(l.location), PoolCode: s.PoolCode, StationName: s.StationName,
			ConnectorID: s.ConnectorID, Energy: s.Energy, EnergyOffPeak: s.EnergyOffPeak, EnergyFlat: s.EnergyFlat,
			EnergyPeak: s.EnergyPeak, Collected: captured[s.TransactionID],
			Kind: kindOf(s, free[s.PoolCode], paid[s.TransactionID], captured[s.TransactionID] > 0),
		}
		if s.StopMotive != nil {
			c.StopMotive = *s.StopMotive
		}
		c.judge(s.Step, cost, now)
		starts[c.TransactionID] = c.Start
		charges = append(charges, c)
	}

	var collected []Payment
	for _, p := range payments {
		if p.PoolCode == l.testPool || !isCaptured(p) {
			continue
		}
		var at time.Time
		if p.TransactionID != nil {
			at = starts[*p.TransactionID]
		}
		if at.IsZero() { // No session, or one that isn't listed
			created, err := time.Parse(time.RFC3339Nano, p.CreatedAt)
			if err != nil {
				return nil, nil, fmt.Errorf("date of payment %d: %w", p.ID, err)
			}
			at = created.In(l.location)
		}
		collected = append(collected, Payment{PoolCode: p.PoolCode, StationName: p.StationName, At: at, Amount: int64(*p.Amount)})
	}
	return charges, collected, nil
}

func isCaptured(p csms.Payment) bool {
	return p.Status == paymentCommitted && p.Category == paymentCategoryOK && p.Amount != nil
}

// kindOf tells how a session was started. A payment that wasn't captured says little: the CSMS links to a session the
// payment its connector held, also one that a driver gave up before another one tapped an RFID card.
func kindOf(s csms.Session, free, paid, captured bool) Kind {
	switch {
	case captured:
		return KindPayment
	case free:
		return KindFree
	case s.KnownCard:
		return KindCard
	case paid || s.WithPayment:
		return KindPayment
	}
	return KindOther
}

// judge decides whether the charge counts, what it is worth and what is wrong with it.
func (c *Charge) judge(step string, cost float64, now time.Time) {
	switch {
	case step != stepCompleted:
		if now.Sub(c.Start) > unfinishedAfter { // Else it goes on now
			c.Issues = append(c.Issues, IssueUnfinished)
		}
		return
	case c.Energy < 0:
		c.Issues = append(c.Issues, IssueEnergyNegative)
		return
	case c.Energy > maxEnergy:
		c.Issues = append(c.Issues, IssueEnergyHigh)
		return
	case c.Energy == 0:
		c.Attempt = true
		return
	}

	c.Counts = true
	if c.EnergyOffPeak < 0 || c.EnergyFlat < 0 || c.EnergyPeak < 0 || c.EnergyOffPeak+c.EnergyFlat+c.EnergyPeak > c.Energy+bandSlack {
		c.EnergyOffPeak, c.EnergyFlat, c.EnergyPeak = 0, 0, 0 // Wrong: its bands aren't known
	}
	kWh := float64(c.Energy) / 1000
	costLow := false
	if cost < 0 || cost > maxPrice*kWh+0.01 {
		c.Issues = append(c.Issues, IssueCostHigh)
	} else {
		c.Value = toCents(cost)
		if costLow = c.Kind != KindFree && c.Energy >= minPriced && cost < minPrice*kWh; costLow {
			c.Issues = append(c.Issues, IssueCostLow)
		}
	}
	switch {
	case c.Kind != KindPayment:
	case c.Collected == 0:
		if (c.Value >= minCollectable || costLow) && now.Sub(c.Start) > settledAfter {
			c.Issues = append(c.Issues, IssueNotCollected)
		}
	case c.Value-c.Collected >= minCollectable:
		c.Issues = append(c.Issues, IssueCollectedShort)
	}
}

// toCents rounds euros to cents by their decimals: 4.395 is 4.40, though as a float it is a little less.
func toCents(euros float64) int64 {
	return int64(math.Round(math.Round(euros*1e6) / 1e4))
}
