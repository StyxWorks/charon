package services

import (
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const observedProxy = "172.18.0.5"

// observerFixture drives a ProxyObserver with a clock the test moves.
type observerFixture struct {
	*ProxyObserver
	clock time.Time
}

func newObserverFixture() *observerFixture {
	f := &observerFixture{clock: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	f.ProxyObserver = NewProxyObserver(func() time.Time { return f.clock })
	return f
}

// send observes n requests from ip at the current time.
func (f *observerFixture) send(ip string, forwarded bool, n int) {
	for range n {
		f.Observe(PeerObservation{RemoteIP: ip, Forwarded: forwarded, Time: f.clock})
	}
}

func (f *observerFixture) establishedAddrs(trusted ...string) []string {
	out := []string{}
	for _, p := range f.Established(prefixes(trusted...)) {
		out = append(out, p.Address.String())
	}
	return out
}

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, p := range list {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

func TestProxyObserver_NeedsEnoughRequests(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 19)
	assert.Empty(t, f.establishedAddrs())

	f.send(observedProxy, true, 1)
	assert.Equal(t, []ObservedPeer{{
		Address: netip.MustParseAddr(observedProxy), Requests: 20, ForwardedRequests: 20, LastSeen: f.clock,
	}}, f.Established(nil))
}

func TestProxyObserver_NeedsTheHeaderOnNearlyEveryRequest(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 95)
	f.send(observedProxy, false, 5)
	assert.Equal(t, []string{observedProxy}, f.establishedAddrs(), "exactly 95%")

	f.send(observedProxy, false, 1)
	assert.Empty(t, f.establishedAddrs(), "computed from the current counters, not remembered")
}

func TestProxyObserver_StartsARecordOnlyOnAForwardedRequest(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, false, 50)
	f.send(observedProxy, true, 20)
	require.Len(t, f.Established(nil), 1)
	assert.Equal(t, 20, f.Established(nil)[0].Requests)
}

func TestProxyObserver_HalvingKeepsTheShare(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 950)
	f.send(observedProxy, false, 49)
	require.Equal(t, 999, f.Established(nil)[0].Requests)

	f.send(observedProxy, false, 1)
	got := f.Established(nil)
	require.Len(t, got, 1, "still 95%")
	assert.Equal(t, 500, got[0].Requests)
	assert.Equal(t, 475, got[0].ForwardedRequests)

	f.send(observedProxy, false, 1)
	assert.Empty(t, f.establishedAddrs())
}

func TestProxyObserver_NormalisesAndFiltersPeers(t *testing.T) {
	for _, tc := range []struct {
		remote string
		want   []string
	}{
		{"::ffff:172.18.0.5", []string{"172.18.0.5"}},
		{"fe80::1%eth0", []string{"fe80::1"}},
		{"fd00::5", []string{"fd00::5"}},
		{"100.64.0.9", []string{"100.64.0.9"}},
		{"127.0.0.1", []string{}},
		{"::1", []string{}},
		{"203.0.113.7", []string{}},
		{"2001:db8::1", []string{}},
		{"", []string{}},
		{"not-an-address", []string{}},
	} {
		t.Run(tc.remote, func(t *testing.T) {
			f := newObserverFixture()
			f.send(tc.remote, true, 20)
			assert.Equal(t, tc.want, f.establishedAddrs())
		})
	}
}

func TestProxyObserver_TrustedPeersHoldNoSlot(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 20)
	f.SetTrusted(prefixes("172.18.0.0/16"))
	assert.Empty(t, f.peers, "a peer that becomes trusted is dropped")

	f.send(observedProxy, true, 20)
	assert.Empty(t, f.peers)

	f.SetTrusted(nil)
	assert.Empty(t, f.establishedAddrs())
	f.send(observedProxy, true, 19)
	assert.Empty(t, f.establishedAddrs(), "a peer that stops being trusted is counted afresh")
	f.send(observedProxy, true, 1)
	assert.Equal(t, []string{observedProxy}, f.establishedAddrs())
}

func TestProxyObserver_SetTrustedCopiesTheList(t *testing.T) {
	f := newObserverFixture()
	list := prefixes("172.18.0.0/16")
	f.SetTrusted(list)
	list[0] = netip.MustParsePrefix("10.0.0.0/8")
	f.send(observedProxy, true, 20)
	assert.Empty(t, f.establishedAddrs())
}

func TestProxyObserver_EstablishedFiltersWithTheCallersList(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 20)
	assert.Empty(t, f.establishedAddrs("172.18.0.5/32"))
	assert.Equal(t, []string{observedProxy}, f.establishedAddrs("10.0.0.0/8"))
}

func TestProxyObserver_EstablishedOrder(t *testing.T) {
	f := newObserverFixture()
	f.send("10.0.0.9", true, 20)
	f.send("10.0.0.2", true, 20)
	f.send("10.0.0.5", true, 30)
	assert.Equal(t, []string{"10.0.0.5", "10.0.0.2", "10.0.0.9"}, f.establishedAddrs())
}

func TestProxyObserver_ExpiresAfterTheLastForwardedRequest(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 100)
	seen := f.clock

	f.clock = seen.Add(23 * time.Hour)
	f.send(observedProxy, false, 1)
	got := f.Established(nil)
	require.Len(t, got, 1)
	assert.Equal(t, seen, got[0].LastSeen)

	f.clock = seen.Add(24 * time.Hour)
	assert.Empty(t, f.establishedAddrs(), "a request without the header does not extend it")
	assert.Empty(t, f.peers)
}

func TestProxyObserver_ExpiredPeerIsCountedAfresh(t *testing.T) {
	f := newObserverFixture()
	f.send(observedProxy, true, 100)
	f.clock = f.clock.Add(25 * time.Hour)
	f.send(observedProxy, true, 1)
	assert.Empty(t, f.establishedAddrs(), "nothing read the table in between")
	assert.Equal(t, 1, f.peers[netip.MustParseAddr(observedProxy)].requests)
}

func TestProxyObserver_LogTimes(t *testing.T) {
	f := newObserverFixture()
	for range 20 {
		f.Observe(PeerObservation{RemoteIP: observedProxy, Forwarded: true, Time: f.clock.Add(time.Hour)})
	}
	f.Observe(PeerObservation{RemoteIP: observedProxy, Forwarded: true, Time: f.clock.Add(-time.Hour)})
	require.Len(t, f.Established(nil), 1)
	assert.Equal(t, f.clock, f.Established(nil)[0].LastSeen, "a future time counts as now, an older one does not move it back")

	f.Observe(PeerObservation{RemoteIP: "10.0.0.1", Forwarded: true, Time: f.clock.Add(-24 * time.Hour)})
	assert.Len(t, f.peers, 1, "a request that is already too old starts no record")
}

func TestProxyObserver_FullTableReplacesTheSmallestUnestablishedRecord(t *testing.T) {
	f := newObserverFixture()
	for i := range maxObservedPeers {
		f.send(fmt.Sprintf("10.0.0.%d", i+1), true, 20)
	}
	f.send(observedProxy, true, 20)
	require.Len(t, f.peers, maxObservedPeers)
	assert.NotContains(t, f.establishedAddrs(), observedProxy, "an established record is never replaced")

	// Two records stop being established; the one with fewer requests goes.
	f.send("10.0.0.7", false, 5)
	f.send("10.0.0.8", false, 4)
	f.send(observedProxy, true, 20)
	require.Len(t, f.peers, maxObservedPeers)
	assert.Contains(t, f.establishedAddrs(), observedProxy)
	assert.NotContains(t, f.peers, netip.MustParseAddr("10.0.0.8"))
	assert.Contains(t, f.peers, netip.MustParseAddr("10.0.0.7"))
}

func TestProxyObserver_FullTableDropsExpiredRecordsFirst(t *testing.T) {
	f := newObserverFixture()
	for i := range maxObservedPeers {
		f.send(fmt.Sprintf("10.0.0.%d", i+1), true, 20)
	}
	f.clock = f.clock.Add(24 * time.Hour)
	f.send(observedProxy, true, 20)
	assert.Equal(t, []string{observedProxy}, f.establishedAddrs())
}

func TestProxyObserver_ConcurrentUse(t *testing.T) {
	o := NewProxyObserver(time.Now)
	var wg sync.WaitGroup
	for worker := range 4 {
		wg.Go(func() {
			for i := range 500 {
				o.Observe(PeerObservation{RemoteIP: fmt.Sprintf("10.0.%d.%d", worker, i%100), Forwarded: true, Time: time.Now()})
			}
		})
		wg.Go(func() {
			for range 100 {
				o.SetTrusted(prefixes("10.0.0.0/24"))
				o.Established(nil)
			}
		})
	}
	wg.Wait()
	assert.LessOrEqual(t, len(o.peers), maxObservedPeers)
}
