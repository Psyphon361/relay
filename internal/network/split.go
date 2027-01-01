package network

import (
	"crypto/tls"
	"io"
	"net"
	"sync"
	"time"
)

const (
	tlsHandshakeByte = 0x16
	// firstByteTimeout matches the HTTP server's header timeout, which cannot
	// apply until a connection has been classified.
	firstByteTimeout = 10 * time.Second
)

// SplitListener serves TLS and plain HTTP on one port. Accept returns a
// *tls.Conn for connections that open with a TLS handshake.
type SplitListener struct {
	base   *net.TCPListener
	config *tls.Config
	ready  chan acceptResult
	done   chan struct{}
	mu     sync.Mutex
	// waiting holds connections that have not sent a byte; nil once closed.
	waiting map[net.Conn]struct{}
}

type acceptResult struct {
	conn net.Conn
	err  error
}

// NewSplitListener takes ownership of base.
func NewSplitListener(base *net.TCPListener, config *tls.Config) *SplitListener {
	l := &SplitListener{base: base, config: config, ready: make(chan acceptResult),
		done: make(chan struct{}), waiting: make(map[net.Conn]struct{})}
	go l.run()
	return l
}

func (l *SplitListener) run() {
	for {
		conn, err := l.base.AcceptTCP()
		if err != nil {
			// The HTTP server decides whether to back off or give up. Accept
			// takes one error at a time, so this loop follows its pace.
			select {
			case l.ready <- acceptResult{err: err}:
				continue
			case <-l.done:
				return
			}
		}
		go l.classify(conn)
	}
}

func (l *SplitListener) classify(conn *net.TCPConn) {
	l.mu.Lock()
	if l.waiting == nil {
		l.mu.Unlock()
		conn.Close()
		return
	}
	l.waiting[conn] = struct{}{}
	l.mu.Unlock()

	peeked := &peekedConn{TCPConn: conn, pending: true}
	conn.SetReadDeadline(time.Now().Add(firstByteTimeout))
	_, err := io.ReadFull(conn, peeked.first[:])
	conn.SetReadDeadline(time.Time{})

	l.mu.Lock()
	delete(l.waiting, conn)
	l.mu.Unlock()
	if err != nil {
		conn.Close()
		return
	}
	var result net.Conn = peeked
	if peeked.first[0] == tlsHandshakeByte {
		result = tls.Server(peeked, l.config)
	}
	select {
	case l.ready <- acceptResult{conn: result}:
	case <-l.done:
		conn.Close()
	}
}

func (l *SplitListener) Accept() (net.Conn, error) {
	select {
	case result := <-l.ready:
		return result.conn, result.err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *SplitListener) Addr() net.Addr { return l.base.Addr() }

// Close also closes connections that Accept has not returned yet.
func (l *SplitListener) Close() error {
	l.mu.Lock()
	waiting := l.waiting
	l.waiting = nil
	if waiting != nil {
		close(l.done)
	}
	for conn := range waiting {
		conn.Close()
	}
	l.mu.Unlock()
	return l.base.Close()
}

// peekedConn replays the first byte. Embedding *net.TCPConn keeps ReadFrom,
// which the HTTP server needs for sendfile, and CloseWrite.
type peekedConn struct {
	*net.TCPConn
	first   [1]byte
	pending bool
}

func (c *peekedConn) Read(p []byte) (int, error) {
	if !c.pending || len(p) == 0 {
		return c.TCPConn.Read(p)
	}
	c.pending = false
	return copy(p, c.first[:]), nil
}

// WriteTo hides the promoted method, which would skip the first byte.
func (c *peekedConn) WriteTo(w io.Writer) (int64, error) {
	var sent int64
	if c.pending {
		c.pending = false
		n, err := w.Write(c.first[:])
		sent = int64(n)
		if err != nil {
			return sent, err
		}
	}
	n, err := c.TCPConn.WriteTo(w)
	return sent + n, err
}
