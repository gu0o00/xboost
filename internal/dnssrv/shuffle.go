package dnssrv

import (
	"math/rand"
	"net"
	"sync"
)

var (
	randMu sync.Mutex
	rng    = rand.New(rand.NewSource(mustSeed()))
)

// randShuffle shuffles in place under lock (called once per answer build).
func randShuffle(ips []net.IP) {
	if len(ips) < 2 {
		return
	}
	randMu.Lock()
	defer randMu.Unlock()
	rng.Shuffle(len(ips), func(i, j int) { ips[i], ips[j] = ips[j], ips[i] })
}
