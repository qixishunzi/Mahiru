package panel

import (
	"bufio"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// mixedListener serves TLS on the panel port and, for connections from this
// machine, plain HTTP too: a reverse proxy set up after installing can then
// forward to http://127.0.0.1:port.
type mixedListener struct {
	net.Listener
	cfg   *tls.Config
	ready chan net.Conn
	errc  chan error
	done  chan struct{}
	once  sync.Once
}

func newMixedListener(inner net.Listener, cfg *tls.Config) *mixedListener {
	l := &mixedListener{Listener: inner, cfg: cfg, ready: make(chan net.Conn), errc: make(chan error, 1), done: make(chan struct{})}
	go l.loop()
	return l
}

func (l *mixedListener) loop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			select {
			case l.errc <- err:
			case <-l.done:
			}
			return
		}
		if !loopback(c.RemoteAddr()) {
			l.hand(tls.Server(c, l.cfg))
			continue
		}
		go func(c net.Conn) {
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second)) // a silent client is dropped
			r := bufio.NewReader(c)
			b, err := r.Peek(1)
			_ = c.SetReadDeadline(time.Time{}) // the server sets its own deadlines
			if err != nil {
				_ = c.Close() // closed or silent before sending anything
				return
			}
			pc := &peekedConn{Conn: c, r: r}
			if b[0] == 0x16 { // TLS handshake record
				l.hand(tls.Server(pc, l.cfg))
			} else {
				l.hand(pc)
			}
		}(c)
	}
}

func (l *mixedListener) hand(c net.Conn) {
	select {
	case l.ready <- c:
	case <-l.done:
		_ = c.Close() // shutting down
	}
}

func (l *mixedListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ready:
		return c, nil
	case err := <-l.errc:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *mixedListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func loopback(a net.Addr) bool {
	t, ok := a.(*net.TCPAddr)
	return ok && t.IP.IsLoopback()
}
