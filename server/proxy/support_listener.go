package proxy

import (
	"net"
	"sync"
	"time"
)

type supportListener struct {
	net.Listener
	authorize func() (bool, error)
	mu        sync.Mutex
	conns     map[*supportConnection]struct{}
	done      chan struct{}
}

type supportConnection struct {
	net.Conn
	listener *supportListener
}

func newSupportListener(listener net.Listener, authorize func() (bool, error), revoke func()) net.Listener {
	l := &supportListener{
		Listener: listener, authorize: authorize,
		conns: make(map[*supportConnection]struct{}), done: make(chan struct{}),
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-l.done:
				return
			case <-ticker.C:
				if ok, err := authorize(); !ok && err == nil {
					_ = l.Close()
					revoke()
					return
				}
			}
		}
	}()
	return l
}

func (l *supportListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ok, _ := l.authorize(); !ok {
			_ = conn.Close()
			continue
		}
		l.mu.Lock()
		select {
		case <-l.done:
			l.mu.Unlock()
			_ = conn.Close()
			return nil, net.ErrClosed
		default:
		}
		x := &supportConnection{Conn: conn, listener: l}
		l.conns[x] = struct{}{}
		l.mu.Unlock()
		return x, nil
	}
}

func (l *supportListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done:
		return net.ErrClosed
	default:
		close(l.done)
	}
	for c := range l.conns {
		_ = c.Conn.Close()
	}
	clear(l.conns)
	return l.Listener.Close()
}

func (c *supportConnection) Close() error {
	c.listener.mu.Lock()
	delete(c.listener.conns, c)
	c.listener.mu.Unlock()
	return c.Conn.Close()
}
