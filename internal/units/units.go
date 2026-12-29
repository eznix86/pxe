package units

import (
	"fmt"
	"time"
)

func Bytes(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 100_000_000:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.0f kB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func Left(d time.Duration) string {
	if seconds := int(d.Round(time.Second).Seconds()); seconds >= 90 {
		return fmt.Sprintf("%dm%02ds left", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%.0fs left", d.Seconds())
}

func Progress(done, total int64) string {
	if total >= 1_000_000 {
		return fmt.Sprintf("%.1f of %.1f MB", float64(done)/1e6, float64(total)/1e6)
	}
	return Bytes(done) + " of " + Bytes(total)
}
