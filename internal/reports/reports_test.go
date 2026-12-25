package reports

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

const testPool = 990009

var madrid = func() *time.Location {
	location, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err)
	}
	return location
}()

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, madrid)

// source is a CSMS with the data of a test.
type source struct {
	sessions      []csms.Session
	installations []csms.Installation
	payments      []csms.Payment
	err           error
	reads         int
}

func (s *source) Sessions(context.Context) ([]csms.Session, []csms.Failure, error) {
	s.reads++
	return s.sessions, nil, s.err
}

func (s *source) Installations(context.Context) ([]csms.Installation, []csms.Failure, error) {
	return s.installations, []csms.Failure{{Source: "http://down", Err: errors.New("HTTP 403")}}, nil
}

func (s *source) AllPayments(context.Context, time.Time, time.Time) ([]csms.Payment, []csms.Failure, error) {
	return s.payments, nil, nil
}

func newLoader(s *source) *Loader {
	l := NewLoader(s, testPool, madrid, slog.New(slog.NewTextHandler(io.Discard, nil)))
	l.now = func() time.Time { return now }
	return l
}

func (s *source) data(t *testing.T) Data {
	t.Helper()
	data, err := newLoader(s).Data(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// add stores a finished session of 10 kWh and 4 € with a card of its pool, changed by change, and returns its id.
func (s *source) add(poolCode int, station string, start time.Time, change func(*csms.Session)) int64 {
	session := csms.Session{
		TransactionID: int64(len(s.sessions) + 1), StartedAt: start.UTC().Format(time.RFC3339Nano), PoolCode: poolCode,
		StationName: station, ConnectorID: 1, Step: "COMPLETED", Energy: 10_000, EnergyFlat: 10_000, Cost: "4.0000", KnownCard: true,
	}
	if change != nil {
		change(&session)
	}
	s.sessions = append(s.sessions, session)
	return session.TransactionID
}

func (s *source) pay(transactionID int64, poolCode int, created time.Time, status, category string, cents int) {
	p := csms.Payment{ID: int64(len(s.payments) + 1), CreatedAt: created.Format(time.RFC3339Nano), PoolCode: poolCode,
		StationName: "A", Status: status, Category: category, Amount: &cents}
	if transactionID != 0 {
		p.TransactionID = &transactionID
	}
	s.payments = append(s.payments, p)
}

func day(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 10, 0, 0, 0, madrid)
}

func year(y int) Period {
	return Period{time.Date(y, 1, 1, 0, 0, 0, 0, madrid), time.Date(y+1, 1, 1, 0, 0, 0, 0, madrid)}
}

func TestOnlyRealChargesCount(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}, {PoolCode: testPool}}}
	s.add(1, "A", day(3, 1), nil)
	s.add(1, "A", day(3, 2), func(x *csms.Session) { x.Energy, x.EnergyFlat, x.Cost = 0, 0, "0" })
	s.add(1, "A", day(3, 3), func(x *csms.Session) { x.Energy, x.Cost = 500_000, "200" })
	s.add(1, "A", day(3, 4), func(x *csms.Session) { x.Energy = -25_000 })
	s.add(1, "A", day(3, 5), func(x *csms.Session) { x.Step = "INPROGRESS" })
	s.add(1, "A", now.Add(-time.Hour), func(x *csms.Session) { x.Step = "INPROGRESS" }) // Charging now
	s.add(1, "A", day(3, 6), func(x *csms.Session) { x.Energy, x.Cost = 2_000, "100" })
	s.add(testPool, "LAB", day(3, 7), nil)

	got := s.data(t).Summarize(year(2026), 0, now)

	if got.Totals != (Totals{Charges: 2, Attempts: 1, Energy: 12_000, Value: 400}) {
		t.Errorf("totals = %+v; want 2 charges of 12 kWh worth 4 €, and an attempt", got.Totals)
	}
	var issues []string
	for _, c := range got.Review {
		issues = append(issues, fmt.Sprint(c.TransactionID, c.Issues))
	}
	want := []string{"7 [cost_high]", "5 [unfinished]", "4 [energy_negative]", "3 [energy_high]"}
	if !slices.Equal(issues, want) {
		t.Errorf("review = %q; want %q", issues, want)
	}
}

func TestMoneyIsWhatWasCapturedOnTheDayOfTheCharge(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}, {PoolCode: 2, FreeMode: true}}}
	paid := s.add(1, "A", time.Date(2026, 3, 31, 23, 30, 0, 0, madrid), func(x *csms.Session) { x.WithPayment, x.KnownCard = true, false })
	failed := s.add(1, "A", day(4, 2), func(x *csms.Session) { x.WithPayment, x.KnownCard = true, false })
	pending := s.add(1, "A", now.Add(-24*time.Hour), func(x *csms.Session) { x.WithPayment, x.KnownCard = true, false })
	test := s.add(1, "A", day(4, 3), func(x *csms.Session) { x.KnownCard = false })
	s.add(2, "F", day(4, 4), nil)
	s.pay(paid, 1, day(4, 1), "COMMITTED", "LIVE", 390) // Captured in April, for a charge of March
	s.pay(failed, 1, day(4, 2), "ERROR", "LIVE", 0)
	s.pay(pending, 1, now, "AUTHORIZED", "LIVE", 0)
	s.pay(test, 1, day(4, 3), "COMMITTED", "TEST", 400)
	s.pay(0, 1, day(4, 5), "COMMITTED", "LIVE", 100) // Without a session
	s.pay(0, testPool, day(4, 5), "COMMITTED", "LIVE", 999)

	data := s.data(t)
	got := data.Summarize(year(2026), 0, now)
	if got.Collected != 490 || got.Value != 5*400 {
		t.Errorf("collected %d and value %d; want 490 and 2000", got.Collected, got.Value)
	}
	if march := got.Steps[2]; march.Start.Month() != 3 || march.Collected != 390 || march.Charges != 1 {
		t.Errorf("March = %+v; want the charge of its last hour and its money", march)
	}
	if len(got.Review) != 2 || got.Review[0].TransactionID != test || got.Review[1].TransactionID != failed ||
		got.Review[1].Issues[0] != IssueNotCollected || !got.Review[1].Counts {
		t.Errorf("review = %+v; want the charges with a test payment and with a failed one, which count", got.Review)
	}
	if got.Kinds[KindPayment].Charges != 4 || got.Kinds[KindFree].Charges != 1 {
		t.Errorf("kinds = %+v; want 4 with payment and 1 free", got.Kinds)
	}
}

func TestAPaymentThatWasNotCapturedDoesNotMakeACardChargeOne(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}}}
	card := s.add(1, "A", day(4, 1), func(x *csms.Session) { x.WithPayment = true }) // After a driver gave up paying
	s.pay(card, 1, day(4, 1), "PENDING", "LIVE", 0)
	both := s.add(1, "A", day(4, 2), nil)
	s.pay(both, 1, day(4, 2), "COMMITTED", "LIVE", 400)

	got := s.data(t).Summarize(year(2026), 0, now)

	if got.Kinds[KindCard].Charges != 1 || got.Kinds[KindPayment].Charges != 1 || len(got.Review) != 0 {
		t.Errorf("kinds %+v, review %+v; want a card charge, a paid one and nothing to review", got.Kinds, got.Review)
	}
}

func TestChargesThatDoNotMatchTheirMoneyAreReviewed(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}, {PoolCode: 2, FreeMode: true}}}
	paid := func(cost string) func(*csms.Session) {
		return func(x *csms.Session) { x.Cost, x.WithPayment, x.KnownCard = cost, true, false }
	}
	s.pay(s.add(1, "A", day(4, 1), paid("4.0000")), 1, day(4, 1), "COMMITTED", "LIVE", 390)            // A few cents
	s.pay(s.add(1, "A", day(4, 2), paid("4.0000")), 1, day(4, 2), "COMMITTED", "LIVE", 100)            // Short
	s.pay(s.add(1, "A", day(4, 3), paid("0.0036")), 1, day(4, 3), "CANCELED", "LIVE", 0)               // Its cost was lost, so nothing was asked
	s.add(1, "A", day(4, 4), func(x *csms.Session) { x.Cost = "0" })                                   // The same with an RFID card
	s.add(1, "A", day(4, 5), func(x *csms.Session) { x.Energy, x.EnergyFlat, x.Cost = 500, 500, "0" }) // Too little to say
	s.add(2, "F", day(4, 6), func(x *csms.Session) { x.Cost = "0" })                                   // Free

	var issues []string
	for _, c := range s.data(t).Summarize(year(2026), 0, now).Review {
		issues = append(issues, fmt.Sprint(c.TransactionID, c.Issues))
	}
	if want := []string{"4 [cost_low]", "3 [cost_low not_collected]", "2 [collected_short]"}; !slices.Equal(issues, want) {
		t.Errorf("review = %q; want %q", issues, want)
	}
}

func TestTheBandsNeverExceedTheEnergy(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}}}
	s.add(1, "A", day(4, 1), func(x *csms.Session) { x.Energy, x.EnergyFlat, x.Cost = 2_000, 800_000, "0.80" })
	s.add(1, "A", day(4, 2), func(x *csms.Session) { x.EnergyFlat, x.EnergyPeak = 12_000, -2_000 })
	s.add(1, "A", day(4, 3), func(x *csms.Session) { x.EnergyFlat, x.EnergyPeak = 4_000, 6_005 }) // Rounded

	got := s.data(t).Summarize(year(2026), 0, now)

	if got.Energy != 22_000 || got.OffPeak != 0 || got.Flat != 4_000 || got.Peak != 6_005 {
		t.Errorf("energy %d in bands %d, %d and %d; want only those of the last charge", got.Energy, got.OffPeak, got.Flat, got.Peak)
	}
}

func TestCostsAreRoundedByTheirDecimals(t *testing.T) {
	for euros, cents := range map[float64]int64{4.395: 440, 4.3949: 439, 0: 0, 12.1: 1210, 0.005: 1} {
		if got := toCents(euros); got != cents {
			t.Errorf("%v € = %d cents; want %d", euros, got, cents)
		}
	}
}

func TestAStationIsInUseForAYearAfterItsLastCharge(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}}}
	s.add(1, "NOW", day(12, 1), nil)
	s.add(1, "OLD", now.AddDate(-1, 0, -1), nil)
	s.add(1, "TEST", day(12, 1), func(x *csms.Session) { x.Energy, x.EnergyFlat = 0, 0 })

	if got := s.data(t).InUse(now); len(got) != 1 || !got[Station{1, "NOW"}] {
		t.Errorf("in use = %v; want NOW alone", got)
	}
}

func TestAPeriodIsComparedWithTheSamePartOfTheYearBefore(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}, {PoolCode: 2}}}
	s.add(1, "A", time.Date(2025, 1, 2, 9, 0, 0, 0, madrid), nil)
	s.add(1, "A", time.Date(2025, 12, 25, 11, 0, 0, 0, madrid), nil)
	s.add(1, "A", time.Date(2025, 12, 28, 11, 0, 0, 0, madrid), nil) // After this moment of last year
	s.add(1, "A", day(1, 5), nil)
	s.add(2, "B", day(6, 5), nil)
	data := s.data(t)

	if got := data.Summarize(year(2026), 0, now); got.Previous == nil || got.Previous.Charges != 2 || got.Charges != 2 {
		t.Errorf("2026 = %+v against %+v; want 2 charges against 2", got.Totals, got.Previous)
	}
	if got := data.Summarize(year(2025), 0, now); got.Previous != nil {
		t.Errorf("2025 is compared with %+v; want nothing, there was no data", got.Previous)
	}
	if got := data.Summarize(year(2026), 2, now); got.Previous != nil || got.Charges != 1 || len(got.Stations) != 1 || got.Stations[0].StationName != "B" {
		t.Errorf("installation 2 = %+v; want its charge, not compared: it is new", got)
	}
}

func TestTheStepsCoverThePeriodAcrossTheDSTChanges(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}}}
	s.add(1, "A", time.Date(2026, 3, 29, 0, 30, 0, 0, madrid), nil) // The clocks go forward that night
	s.add(1, "A", time.Date(2026, 3, 30, 0, 30, 0, 0, madrid), nil)
	period := Period{time.Date(2026, 3, 1, 0, 0, 0, 0, madrid), time.Date(2026, 4, 1, 0, 0, 0, 0, madrid)}

	got := s.data(t).Summarize(period, 0, now)

	if got.Monthly || len(got.Steps) != 31 || got.Steps[28].Charges != 1 || got.Steps[29].Charges != 1 {
		t.Errorf("steps = %+v; want 31 days with a charge on the 29th and the 30th", got.Steps)
	}
	if got := s.data(t).Summarize(year(2026), 0, now); !got.Monthly || len(got.Steps) != 12 || got.Steps[2].Charges != 2 {
		t.Errorf("steps of the year = %+v; want 12 months with two charges in March", got.Steps)
	}
}

func TestSilentInstallationsWereUsedAndNoLongerAre(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}, {PoolCode: 2}, {PoolCode: 3}, {PoolCode: 4}}}
	for i := range 6 {
		s.add(1, "A", day(9, 1+i), nil)                   // Stopped in September
		s.add(2, "B", day(12, 10+i), nil)                 // In use
		s.add(3, "C", day(1, 1+i).AddDate(-1, 0, 0), nil) // Long ago
	}
	s.add(4, "D", day(9, 1), nil) // Hardly ever used

	got := s.data(t).Silent(now)

	if len(got) != 1 || got[0].PoolCode != 1 || got[0].Charges != 6 || !got[0].LastCharge.Equal(day(9, 6)) {
		t.Errorf("silent = %+v; want installation 1, with 6 charges until 6 September", got)
	}
}

func TestTheDataIsKeptAndServedWhenTheCSMSFails(t *testing.T) {
	s := &source{installations: []csms.Installation{{PoolCode: 1}}}
	s.add(1, "A", day(3, 1), nil)
	l := newLoader(s)
	at := now
	l.now = func() time.Time { return at }
	read := func() (Data, error) { return l.Data(context.Background()) }

	for range 2 {
		if data, err := read(); err != nil || data.Stale || s.reads != 1 {
			t.Fatalf("Data = stale %v, %v after %d reads; want one read", data.Stale, err, s.reads)
		}
	}
	s.err, at = errors.New("down"), now.Add(11*time.Minute)
	for range 2 { // The second one doesn't insist
		if data, err := read(); err != nil || !data.Stale || len(data.Charges) != 1 || s.reads != 2 {
			t.Fatalf("Data = stale %v, %v after %d reads; want the last data after a failed read", data.Stale, err, s.reads)
		}
	}
	s.err, at = nil, at.Add(2*time.Minute)
	if data, err := read(); err != nil || data.Stale || !data.ReadAt.Equal(at) {
		t.Errorf("Data = read at %v, stale %v, %v; want it read again", data.ReadAt, data.Stale, err)
	}

	s.err, s.reads, at = errors.New("down"), 0, now
	empty := newLoader(s)
	empty.now = func() time.Time { return at }
	for range 3 {
		if _, err := empty.Data(context.Background()); err == nil {
			t.Error("no error without any data")
		}
	}
	at = at.Add(20 * time.Second)
	if _, _ = empty.Data(context.Background()); s.reads != 2 {
		t.Errorf("%d reads; want one, and another after a pause", s.reads)
	}
}

func TestARowThatCannotBeReadFailsLoudly(t *testing.T) {
	for name, change := range map[string]func(*csms.Session){
		"start": func(x *csms.Session) { x.StartedAt = "yesterday" },
		"cost":  func(x *csms.Session) { x.Cost = "free" },
	} {
		s := &source{installations: []csms.Installation{{PoolCode: 1}}}
		s.add(1, "A", day(3, 1), change)
		if _, err := newLoader(s).Data(context.Background()); err == nil {
			t.Errorf("a session with a wrong %s was accepted", name)
		}
	}
}
