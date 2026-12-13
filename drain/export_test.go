package drain

import "time"

func SetLockNotice(d time.Duration) (restore func()) {
	old := lockNotice
	lockNotice = d
	return func() { lockNotice = old }
}
