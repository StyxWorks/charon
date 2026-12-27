package services

import (
	"cmp"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/styxworks/charon/backend/internal/ratelimit"
)

const (
	// maxObservedPeers bounds the memory the observer uses.
	maxObservedPeers = 64
	// observedPeerTTL is how long a record outlives its last forwarded request.
	observedPeerTTL = 24 * time.Hour
	// observedHalvingPoint is the request count at which both counters are halved, so recent traffic decides.
	observedHalvingPoint = 1000

	// A peer is established from this many requests, with a forwarded address on this share of them. This filters
	// noise and is not a security control: an administrator decides whether to trust the peer.
	establishedMinRequests    = 20
	establishedForwardedShare = 95 // percent
)

// PeerObservation is what the observer needs from one access log line.
type PeerObservation struct {
	RemoteIP  string
	Forwarded bool // at least one non-blank X-Forwarded-For value
	Time      time.Time
}

// ObservedPeer is an untrusted private address whose requests regularly name a forwarded address.
type ObservedPeer struct {
	Address           netip.Addr
	Requests          int // counted requests; both counters are halved from time to time
	ForwardedRequests int
	LastSeen          time.Time // of the last forwarded request
}

// peerRecord counts the requests of one peer.
type peerRecord struct {
	requests      int
	forwarded     int
	lastForwarded time.Time
}

func (r *peerRecord) established() bool {
	return r.requests >= establishedMinRequests && r.forwarded*100 >= r.requests*establishedForwardedShare
}

func (r *peerRecord) expired(now time.Time) bool {
	return now.Sub(r.lastForwarded) >= observedPeerTTL
}

// ProxyObserver finds private addresses that act like a reverse proxy but are not trusted. It keeps its counts in
// memory only and is safe for concurrent use.
type ProxyObserver struct {
	now func() time.Time

	mu      sync.Mutex
	trusted []netip.Prefix // copy of the list in force, so no line needs a database read
	peers   map[netip.Addr]*peerRecord
}

// NewProxyObserver returns an empty observer that reads the time from now.
func NewProxyObserver(now func() time.Time) *ProxyObserver {
	return &ProxyObserver{now: now, peers: make(map[netip.Addr]*peerRecord)}
}

// Observe counts one request. Peers that are not private, or that are trusted, are ignored.
func (o *ProxyObserver) Observe(p PeerObservation) {
	addr, err := netip.ParseAddr(p.RemoteIP)
	if err != nil {
		return
	}
	addr = addr.WithZone("").Unmap()
	if ratelimit.ClassifyAddr(addr) != ratelimit.ScopePrivate {
		return
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if anyPrefixContains(o.trusted, addr) {
		return
	}

	now := o.now()
	record := o.peers[addr]
	if record != nil && record.expired(now) {
		delete(o.peers, addr)
		record = nil
	}
	if record == nil {
		record = &peerRecord{lastForwarded: earlier(p.Time, now)}
		if !p.Forwarded || record.expired(now) || !o.makeRoom(now) {
			return
		}
		o.peers[addr] = record
	}

	record.requests++
	if p.Forwarded {
		record.forwarded++
		if seen := earlier(p.Time, now); seen.After(record.lastForwarded) {
			record.lastForwarded = seen
		}
	}
	if record.requests >= observedHalvingPoint {
		record.requests /= 2
		record.forwarded /= 2
	}
}

// SetTrusted replaces the copy of the trust list and forgets the peers it covers, so a trusted peer never holds a
// slot and is counted afresh when it stops being trusted.
func (o *ProxyObserver) SetTrusted(trusted []netip.Prefix) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.trusted = slices.Clone(trusted)
	maps.DeleteFunc(o.peers, func(addr netip.Addr, _ *peerRecord) bool { return anyPrefixContains(o.trusted, addr) })
}

// Established returns the established peers that trusted, the list the caller just read, does not cover. The busiest
// peer comes first; equally busy ones are ordered by address.
func (o *ProxyObserver) Established(trusted []netip.Prefix) []ObservedPeer {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.dropExpired(o.now())

	var out []ObservedPeer
	for addr, r := range o.peers {
		if r.established() && !anyPrefixContains(trusted, addr) {
			out = append(out, ObservedPeer{
				Address: addr, Requests: r.requests, ForwardedRequests: r.forwarded, LastSeen: r.lastForwarded,
			})
		}
	}
	slices.SortFunc(out, func(a, b ObservedPeer) int {
		return cmp.Or(cmp.Compare(b.Requests, a.Requests), a.Address.Compare(b.Address))
	})
	return out
}

// makeRoom reports whether a new record fits. In a full table it removes expired records or, when there are none, the
// record with the fewest requests that is not established. The caller holds o.mu.
func (o *ProxyObserver) makeRoom(now time.Time) bool {
	if len(o.peers) < maxObservedPeers {
		return true
	}
	o.dropExpired(now)
	if len(o.peers) < maxObservedPeers {
		return true
	}
	var victim netip.Addr
	fewest := 0
	for addr, r := range o.peers {
		if !r.established() && (!victim.IsValid() || r.requests < fewest) {
			victim, fewest = addr, r.requests
		}
	}
	delete(o.peers, victim)
	return victim.IsValid()
}

// dropExpired removes the expired records. The caller holds o.mu.
func (o *ProxyObserver) dropExpired(now time.Time) {
	maps.DeleteFunc(o.peers, func(_ netip.Addr, r *peerRecord) bool { return r.expired(now) })
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func anyPrefixContains(list []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(addr) })
}
