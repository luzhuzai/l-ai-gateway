package ports

import "time"

type WallClock struct{}

func (WallClock) Now() time.Time { return time.Now() }
func (WallClock) NewTimer(d time.Duration) Timer {
	return wallTimer{time.NewTimer(d)}
}

type wallTimer struct{ *time.Timer }

func (t wallTimer) C() <-chan time.Time { return t.Timer.C }
