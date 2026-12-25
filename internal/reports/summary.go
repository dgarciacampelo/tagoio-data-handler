// This file adds the charges up: over a period, by installation, station, kind and time.

package reports

import (
	"cmp"
	"slices"
	"time"
)

const (
	// maxDays is the longest period drawn day by day; a longer one goes by month.
	maxDays = 62
	// silentAfter and minCharges tell which installations stopped being used: no charge for that long, and up to a year,
	// after at least that many in the year before.
	silentAfter = 30 * 24 * time.Hour
	minCharges  = 5
)

// Period is the time from Since to just before Until.
type Period struct{ Since, Until time.Time }

func (p Period) contains(t time.Time) bool { return !t.Before(p.Since) && t.Before(p.Until) }

// YearBefore returns the same period a year before.
func (p Period) YearBefore() Period {
	return Period{p.Since.AddDate(-1, 0, 0), p.Until.AddDate(-1, 0, 0)}
}

// Totals adds up some charges and payments. Energy is in Wh and money in cents, VAT included.
type Totals struct {
	Charges   int
	Attempts  int // Ended without energy: not charges
	Energy    int64
	Value     int64 // At the installations' rates, whoever pays: not an income
	Collected int64 // Captured by card
}

func (t *Totals) addCharge(c Charge) {
	if c.Attempt {
		t.Attempts++
	}
	if !c.Counts {
		return
	}
	t.Charges++
	t.Energy += c.Energy
	t.Value += c.Value
}

// Step is a day or a month of the period.
type Step struct {
	Start time.Time
	Totals
}

// Group is the part of an installation (StationName "") or of one of its stations.
type Group struct {
	PoolCode    int
	StationName string
	Totals
	LastCharge time.Time // Of any time, not only of the period; zero: never
}

// Summary is the report of a period.
type Summary struct {
	Totals
	Previous      *Totals // The same period a year before; nil when there was nothing yet to compare with
	Monthly       bool    // Steps are months, not days
	Steps         []Step
	Kinds         map[Kind]Totals
	Installations []Group // Those with charges, attempts or payments in the period
	Stations      []Group // Every one that was ever used, also without anything in the period
	OffPeak       int64   // Energy by tariff band; what is left of the total isn't known (older sessions)
	Flat          int64
	Peak          int64
	StopMotives   map[string]int
	Review        []Charge // With an issue, the latest first
}

// Summarize makes the report of a period, of one installation when poolCode isn't 0. A period that hasn't ended is
// compared with the same part of the year before.
func (d Data) Summarize(period Period, poolCode int, now time.Time) Summary {
	if period.Until.After(now) {
		period.Until = now
	}
	s := Summary{
		Monthly: period.Until.Sub(period.Since) > maxDays*24*time.Hour,
		Kinds:   map[Kind]Totals{}, StopMotives: map[string]int{},
	}
	s.Steps = steps(period, s.Monthly)
	before, previous := period.YearBefore(), Totals{}
	// It compares when there were charges from the start of the year before, or nearly: else the growth would be made up
	comparableFrom, isComparable := before.Since.Add(before.Until.Sub(before.Since)/10), false
	installations, stations := map[int]*Group{}, map[Station]*Group{}
	groups := func(poolCode int, stationName string) [2]*Group {
		key := Station{poolCode, stationName}
		if installations[poolCode] == nil {
			installations[poolCode] = &Group{PoolCode: poolCode}
		}
		if stations[key] == nil {
			stations[key] = &Group{PoolCode: poolCode, StationName: stationName}
		}
		return [2]*Group{installations[poolCode], stations[key]}
	}

	for _, c := range d.Charges {
		if poolCode != 0 && c.PoolCode != poolCode {
			continue
		}
		if c.Counts && c.Start.Before(comparableFrom) {
			isComparable = true
		}
		in := groups(c.PoolCode, c.StationName)
		if c.Counts {
			for _, g := range in {
				if c.Start.After(g.LastCharge) {
					g.LastCharge = c.Start
				}
			}
		}
		if before.contains(c.Start) {
			previous.addCharge(c)
		}
		if !period.contains(c.Start) {
			continue
		}

		s.addCharge(c)
		for _, g := range in {
			g.addCharge(c)
		}
		if step := s.stepOf(c.Start); step != nil {
			step.addCharge(c)
		}
		kind := s.Kinds[c.Kind]
		kind.addCharge(c)
		s.Kinds[c.Kind] = kind
		if c.Counts {
			s.OffPeak += c.EnergyOffPeak
			s.Flat += c.EnergyFlat
			s.Peak += c.EnergyPeak
			s.StopMotives[c.StopMotive]++
		}
		if len(c.Issues) > 0 {
			s.Review = append(s.Review, c)
		}
	}

	for _, p := range d.Payments {
		if poolCode != 0 && p.PoolCode != poolCode {
			continue
		}
		if before.contains(p.At) {
			previous.Collected += p.Amount
		}
		if !period.contains(p.At) {
			continue
		}
		s.Collected += p.Amount
		for _, g := range groups(p.PoolCode, p.StationName) {
			g.Collected += p.Amount
		}
		if step := s.stepOf(p.At); step != nil {
			step.Collected += p.Amount
		}
	}

	if isComparable {
		s.Previous = &previous
	}
	s.Installations = slices.DeleteFunc(sorted(installations), func(g Group) bool { return g.Totals == Totals{} })
	s.Stations = sorted(stations)
	slices.Reverse(s.Review)
	return s
}

// sorted returns the groups, the most energy first.
func sorted[K comparable](groups map[K]*Group) []Group {
	list := make([]Group, 0, len(groups))
	for _, g := range groups {
		list = append(list, *g)
	}
	slices.SortFunc(list, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Energy, a.Energy), cmp.Compare(b.Attempts, a.Attempts),
			cmp.Compare(a.PoolCode, b.PoolCode), cmp.Compare(a.StationName, b.StationName))
	})
	return list
}

// steps returns the days or the months of a period, all of them: the ones without charges too.
func steps(period Period, monthly bool) []Step {
	var list []Step
	year, month, day := period.Since.Date()
	if monthly {
		day = 1
	}
	for i := 0; ; i++ {
		start := time.Date(year, month, day+i, 0, 0, 0, 0, period.Since.Location())
		if monthly {
			start = time.Date(year, month+time.Month(i), 1, 0, 0, 0, 0, period.Since.Location())
		}
		if !start.Before(period.Until) {
			return list
		}
		list = append(list, Step{Start: start})
	}
}

// stepOf returns the step an instant belongs to.
func (s *Summary) stepOf(t time.Time) *Step {
	i, exact := slices.BinarySearchFunc(s.Steps, t, func(step Step, t time.Time) int { return step.Start.Compare(t) })
	if !exact {
		i--
	}
	if i < 0 {
		return nil
	}
	return &s.Steps[i]
}

// Silent is an installation that was used and no longer is.
type Silent struct {
	PoolCode   int
	LastCharge time.Time
	Totals     // Of the year before its last charge
}

// Silent returns the installations whose last charge was from 30 days to a year ago, with at least 5 in the year before
// it, the ones that used the most energy first. The ones that stopped earlier are closed, not failing.
func (d Data) Silent(now time.Time) []Silent {
	last := map[int]time.Time{}
	for _, c := range d.Charges {
		if c.Counts && c.Start.After(last[c.PoolCode]) {
			last[c.PoolCode] = c.Start
		}
	}
	silent := map[int]*Silent{}
	for poolCode, at := range last {
		if age := now.Sub(at); age > silentAfter && at.After(now.AddDate(-1, 0, 0)) {
			silent[poolCode] = &Silent{PoolCode: poolCode, LastCharge: at}
		}
	}
	yearOf := func(s *Silent) Period { return Period{s.LastCharge.AddDate(-1, 0, 0), s.LastCharge.Add(time.Second)} }
	for _, c := range d.Charges {
		if s := silent[c.PoolCode]; s != nil && yearOf(s).contains(c.Start) {
			s.addCharge(c)
		}
	}
	for _, p := range d.Payments {
		if s := silent[p.PoolCode]; s != nil && yearOf(s).contains(p.At) {
			s.Collected += p.Amount
		}
	}

	var list []Silent
	for _, s := range silent {
		if s.Charges >= minCharges {
			list = append(list, *s)
		}
	}
	slices.SortFunc(list, func(a, b Silent) int {
		return cmp.Or(cmp.Compare(b.Energy, a.Energy), cmp.Compare(a.PoolCode, b.PoolCode))
	})
	return list
}

// Station identifies a station; its name alone can repeat in another installation.
type Station struct {
	PoolCode int
	Name     string
}

// InUse returns the stations with a charge in the last year. The CSMS also keeps the ones that were removed, never
// installed or only tested, which it can't tell apart.
func (d Data) InUse(now time.Time) map[Station]bool {
	since := now.AddDate(-1, 0, 0)
	stations := map[Station]bool{}
	for _, c := range d.Charges {
		if c.Counts && c.Start.After(since) {
			stations[Station{c.PoolCode, c.StationName}] = true
		}
	}
	return stations
}
