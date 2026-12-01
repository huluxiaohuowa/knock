package ports

import (
	"crypto/subtle"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/utils/clock"

	"github.com/fatedier/frp/pkg/config/types"
)

const (
	MinPort                    = 1
	MaxPort                    = 65535
	MaxPortReservedDuration    = time.Duration(24) * time.Hour
	CleanReservedPortsInterval = time.Hour
	// Cover the Knock heartbeat grace period while a temporary proxy reconnects.
	reconnectHoldDuration = 15 * time.Second
)

var (
	ErrPortAlreadyUsed = errors.New("port already used")
	ErrPortNotAllowed  = errors.New("port not allowed")
	ErrPortUnAvailable = errors.New("port unavailable")
	ErrNoAvailablePort = errors.New("no available port")
	ErrSupportLease    = errors.New("support relay authorization unavailable")
)

type PortCtx struct {
	ProxyName     string
	Port          int
	Closed        bool
	UpdateTime    time.Time
	holdOnRelease bool
}

type Manager struct {
	reservedPorts map[string]*PortCtx
	usedPorts     map[int]*PortCtx
	heldPorts     map[int]*PortCtx
	freePorts     map[int]struct{}
	supportLeases func(time.Time) (map[string]SupportLease, error)

	bindAddr string
	netType  string
	clock    clock.WithTicker
	mu       sync.Mutex
}

func NewManager(netType string, bindAddr string, allowPorts []types.PortsRange) *Manager {
	return newManagerWithClock(netType, bindAddr, allowPorts, clock.RealClock{})
}

func newManagerWithClock(netType string, bindAddr string, allowPorts []types.PortsRange, clk clock.WithTicker) *Manager {
	if clk == nil {
		clk = clock.RealClock{}
	}
	pm := &Manager{
		reservedPorts: make(map[string]*PortCtx),
		usedPorts:     make(map[int]*PortCtx),
		heldPorts:     make(map[int]*PortCtx),
		freePorts:     make(map[int]struct{}),
		bindAddr:      bindAddr,
		netType:       netType,
		clock:         clk,
	}
	if len(allowPorts) > 0 {
		for _, pair := range allowPorts {
			if pair.Single > 0 {
				pm.freePorts[pair.Single] = struct{}{}
			} else {
				for i := pair.Start; i <= pair.End; i++ {
					pm.freePorts[i] = struct{}{}
				}
			}
		}
	} else {
		for i := MinPort; i <= MaxPort; i++ {
			pm.freePorts[i] = struct{}{}
		}
	}
	go pm.cleanReservedPortsWorker()
	return pm
}

func (pm *Manager) Acquire(name string, port int) (int, error) {
	return pm.acquire(name, "", port, MinPort, MaxPort, 5, false)
}

// AcquireInRange allocates a temporary proxy port and holds it across a brief disconnect.
func (pm *Manager) AcquireInRange(name string, first, last int) (int, error) {
	return pm.AcquireSupport(name, "", first, last)
}

func (pm *Manager) AcquireSupport(name, token string, first, last int) (int, error) {
	return pm.acquire(name, token, 0, first, last, last-first+1, true)
}

// SetSupportLeases configures the source before the manager accepts requests.
func (pm *Manager) SetSupportLeases(load func(time.Time) (map[string]SupportLease, error)) {
	pm.supportLeases = load
}

func (pm *Manager) supportSnapshot() (map[string]SupportLease, error) {
	if pm.supportLeases == nil {
		return nil, nil
	}
	return pm.supportLeases(pm.clock.Now())
}

func (pm *Manager) SupportAuthorized(name, token string) (bool, error) {
	leases, err := pm.supportSnapshot()
	if err != nil {
		return false, err
	}
	lease, ok := leases[supportName(name)]
	return ok && token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(lease.Token)) == 1, nil
}

func supportName(name string) string {
	return name[strings.LastIndexByte(name, '.')+1:]
}

func (pm *Manager) acquire(name, token string, port, first, last, maxAttempts int, holdOnRelease bool) (realPort int, err error) {
	portCtx := &PortCtx{
		ProxyName:     name,
		Closed:        false,
		UpdateTime:    pm.clock.Now(),
		holdOnRelease: holdOnRelease,
	}

	var ok bool

	pm.mu.Lock()
	defer func() {
		if err == nil {
			portCtx.Port = realPort
		}
		pm.mu.Unlock()
	}()
	pm.cleanHeldPortsLocked()

	leases, err := pm.supportSnapshot()
	if err != nil {
		return 0, ErrSupportLease
	}
	pinned := make(map[int]struct{}, len(leases))
	for _, lease := range leases {
		if lease.Port != 0 {
			pinned[lease.Port] = struct{}{}
		}
	}
	if holdOnRelease {
		lease, exists := leases[supportName(name)]
		if exists != (token != "") || exists && subtle.ConstantTimeCompare([]byte(token), []byte(lease.Token)) != 1 {
			return 0, ErrSupportLease
		}
		if lease.Port != 0 {
			_, free := pm.freePorts[lease.Port]
			held := pm.heldPorts[lease.Port]
			if lease.Port < first || lease.Port > last || (!free && (held == nil || held.ProxyName != name)) || !pm.isPortAvailable(lease.Port) {
				return 0, ErrPortUnAvailable
			}
			realPort = lease.Port
			pm.markPortAcquiredLocked(name, realPort, portCtx)
			return
		}
	}

	// check reserved ports first
	if port == 0 {
		if ctx, ok := pm.reservedPorts[name]; ok {
			_, blocked := pinned[ctx.Port]
			heldByProxy := holdOnRelease && pm.heldPorts[ctx.Port] == ctx
			if heldByProxy && (ctx.Port < first || ctx.Port > last || !pm.isPortAvailable(ctx.Port)) {
				return 0, ErrPortUnAvailable
			}
			_, free := pm.freePorts[ctx.Port]
			if !blocked && (heldByProxy || (free && ctx.Port >= first && ctx.Port <= last && pm.isPortAvailable(ctx.Port))) {
				realPort = ctx.Port
				pm.markPortAcquiredLocked(name, realPort, portCtx)
				return
			}
		}
	}

	if port == 0 {
		// get random port
		count := 0
		for k := range pm.freePorts {
			if k < first || k > last {
				continue
			}
			if _, blocked := pinned[k]; blocked {
				continue
			}
			count++
			if count > maxAttempts {
				break
			}
			if pm.isPortAvailable(k) {
				realPort = k
				pm.markPortAcquiredLocked(name, realPort, portCtx)
				break
			}
		}
		if realPort == 0 {
			err = ErrNoAvailablePort
		}
	} else {
		// specified port
		if _, blocked := pinned[port]; blocked {
			return 0, ErrPortAlreadyUsed
		}
		if _, ok = pm.freePorts[port]; ok {
			if pm.isPortAvailable(port) {
				realPort = port
				pm.markPortAcquiredLocked(name, realPort, portCtx)
			} else {
				err = ErrPortUnAvailable
			}
		} else if pm.usedPorts[port] != nil || pm.heldPorts[port] != nil {
			err = ErrPortAlreadyUsed
		} else {
			err = ErrPortNotAllowed
		}
	}
	return
}

// markPortAcquiredLocked records a successful acquisition. pm.mu must be held.
func (pm *Manager) markPortAcquiredLocked(name string, port int, portCtx *PortCtx) {
	pm.usedPorts[port] = portCtx
	pm.reservedPorts[name] = portCtx
	delete(pm.freePorts, port)
	delete(pm.heldPorts, port)
}

func (pm *Manager) isPortAvailable(port int) bool {
	if pm.netType == "udp" {
		addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(pm.bindAddr, strconv.Itoa(port)))
		if err != nil {
			return false
		}
		l, err := net.ListenUDP("udp", addr)
		if err != nil {
			return false
		}
		l.Close()
		return true
	}

	l, err := net.Listen(pm.netType, net.JoinHostPort(pm.bindAddr, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func (pm *Manager) Release(port int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if ctx, ok := pm.usedPorts[port]; ok {
		delete(pm.usedPorts, port)
		ctx.Closed = true
		ctx.UpdateTime = pm.clock.Now()
		if ctx.holdOnRelease {
			pm.heldPorts[port] = ctx
		} else {
			pm.freePorts[port] = struct{}{}
		}
	}
}

// cleanHeldPortsLocked makes expired holds available before any new allocation.
func (pm *Manager) cleanHeldPortsLocked() {
	now := pm.clock.Now()
	for port, ctx := range pm.heldPorts {
		if now.Sub(ctx.UpdateTime) >= reconnectHoldDuration {
			delete(pm.heldPorts, port)
			pm.freePorts[port] = struct{}{}
		}
	}
}

// Release reserved port if it isn't used in last 24 hours.
func (pm *Manager) cleanReservedPortsWorker() {
	pm.cleanReservedPortsWorkerUntil(nil)
}

func (pm *Manager) cleanReservedPortsWorkerUntil(stopCh <-chan struct{}) {
	ticker := pm.clock.NewTicker(CleanReservedPortsInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C():
			pm.cleanReservedPortsOnce()
		case <-stopCh:
			return
		}
	}
}

func (pm *Manager) cleanReservedPortsOnce() {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	pm.cleanHeldPortsLocked()
	for name, ctx := range pm.reservedPorts {
		if ctx.Closed && pm.clock.Since(ctx.UpdateTime) > MaxPortReservedDuration {
			delete(pm.reservedPorts, name)
		}
	}
}
