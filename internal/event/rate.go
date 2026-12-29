package event

import "time"

const rateWindow = time.Second

type sample struct {
	at   time.Time
	done int64
}

type Rate struct{ older, newer sample }

func NewRate(at time.Time, done int64) Rate {
	s := sample{at, done}
	return Rate{s, s}
}

func (r Rate) Add(at time.Time, done int64) Rate {
	if done < r.newer.done {
		return NewRate(at, done)
	}
	if at.Sub(r.newer.at) >= rateWindow {
		r.older, r.newer = r.newer, sample{at, done}
	}
	return r
}

func (r Rate) Speed(at time.Time, done int64) (float64, bool) {
	elapsed := at.Sub(r.older.at).Seconds()
	if r.older.at.IsZero() || elapsed <= 0 || done < r.older.done {
		return 0, false
	}
	return float64(done-r.older.done) / elapsed, true
}
