package ottertrail

import "time"

// SetSecond makes the waits between attempts shorter, until the test ends.
func SetSecond(unit time.Duration) (restore func()) {
	saved := second
	second = unit
	return func() { second = saved }
}
