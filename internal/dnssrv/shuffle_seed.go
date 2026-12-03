package dnssrv

import "time"

func mustSeed() int64 {
	return time.Now().UnixNano()
}
