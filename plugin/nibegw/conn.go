package nibegw

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/evcc-io/evcc/util"
)

const (
	attempts = 3
	// maxStale limits how long a cached value is served while it can't be refreshed
	maxStale = 5 * time.Minute
)

// exchangeTimeout is the time to wait for a response. The heat pump polls the accessory
// about every 2 seconds and answers a single register per poll.
var exchangeTimeout = 5 * time.Second

type value struct {
	data    []byte
	updated time.Time
}

// Conn is a connection to a NibeGW gateway, shared by all plugins using the gateway.
// The gateway broadcasts each response to all its clients, hence responses to other
// clients' requests update the cache, too.
type Conn struct {
	log         *util.Logger
	conn        *net.UDPConn
	read, write *net.UDPAddr

	bus sync.Mutex // serializes requests

	mu      sync.Mutex
	values  map[uint16]value
	pending map[uint16]bool
	changed chan struct{} // closed and replaced on each update
}

var (
	connMu sync.Mutex
	conns  = make(map[string]*Conn)
)

// NewConn returns the shared connection for the given gateway addresses
func NewConn(log *util.Logger, readURI, writeURI string) (*Conn, error) {
	read, err := net.ResolveUDPAddr("udp4", readURI)
	if err != nil {
		return nil, err
	}

	write, err := net.ResolveUDPAddr("udp4", writeURI)
	if err != nil {
		return nil, err
	}

	connMu.Lock()
	defer connMu.Unlock()

	key := read.String() + "/" + write.String()
	if c, ok := conns[key]; ok {
		return c, nil
	}

	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}

	c := &Conn{
		log:     log,
		conn:    conn,
		read:    read,
		write:   write,
		values:  make(map[uint16]value),
		pending: make(map[uint16]bool),
		changed: make(chan struct{}),
	}
	conns[key] = c

	go c.receive()

	return c, nil
}

func (c *Conn) receive() {
	buf := make([]byte, 512)

	for {
		n, addr, err := c.conn.ReadFromUDP(buf)
		if err != nil {
			c.log.ERROR.Printf("receive: %v", err)
			time.Sleep(time.Second)
			continue
		}

		if !addr.IP.Equal(c.read.IP) {
			continue
		}

		cmd, payload, err := parse(buf[:n])
		if err != nil || cmd != cmdReadResponse || len(payload) < 4 {
			continue
		}

		reg := binary.LittleEndian.Uint16(payload)
		c.log.TRACE.Printf("recv: %d % x", reg, payload[2:])

		c.mu.Lock()
		c.values[reg] = value{bytes.Clone(payload[2:]), time.Now()}
		close(c.changed)
		c.changed = make(chan struct{})
		c.mu.Unlock()
	}
}

// await returns the register value once it is newer than the given time
func (c *Conn) await(reg uint16, since time.Time) ([]byte, bool) {
	timeout := time.After(exchangeTimeout)

	for {
		c.mu.Lock()
		v, changed := c.values[reg], c.changed
		c.mu.Unlock()

		if v.updated.After(since) {
			return v.data, true
		}

		select {
		case <-changed:
		case <-timeout:
			return nil, false
		}
	}
}

// query requests the register from the heat pump. The caller must hold the bus lock.
func (c *Conn) query(reg uint16) ([]byte, error) {
	for range attempts {
		since := time.Now()

		if _, err := c.conn.WriteToUDP(readRequest(reg), c.read); err != nil {
			return nil, err
		}

		if b, ok := c.await(reg, since); ok {
			return b, nil
		}
	}

	return nil, fmt.Errorf("register %d: no response from %s", reg, c.read)
}

// update queries the register unless another request already did so while waiting for the bus
func (c *Conn) update(reg uint16, cache time.Duration) ([]byte, error) {
	c.bus.Lock()
	defer c.bus.Unlock()

	c.mu.Lock()
	v := c.values[reg]
	c.mu.Unlock()

	if time.Since(v.updated) <= cache {
		return v.data, nil
	}

	return c.query(reg)
}

// Read returns the raw register value. Values older than cache are refreshed in the
// background since the heat pump is too slow to be queried inside the control loop.
func (c *Conn) Read(reg uint16, cache time.Duration) ([]byte, error) {
	c.mu.Lock()
	v := c.values[reg]
	age := time.Since(v.updated)

	if age > cache && age <= max(cache, maxStale) && !c.pending[reg] {
		c.pending[reg] = true

		go func() {
			_, err := c.update(reg, cache)
			if err != nil {
				c.log.DEBUG.Println(err)
			}

			c.mu.Lock()
			delete(c.pending, reg)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()

	if age <= max(cache, maxStale) {
		return v.data, nil
	}

	return c.update(reg, cache)
}

// Write writes the raw register value and verifies it. Registers are heat pump settings
// kept in non-volatile memory, hence unchanged values are not written.
func (c *Conn) Write(reg uint16, val []byte) error {
	c.bus.Lock()
	defer c.bus.Unlock()

	b, err := c.query(reg)
	if err != nil {
		return err
	}

	if bytes.HasPrefix(b, val) {
		return nil
	}

	// The write response does not identify the register or client. Read back instead.
	for range attempts {
		c.log.DEBUG.Printf("write: %d % x", reg, val)

		if _, err := c.conn.WriteToUDP(writeRequest(reg, val), c.write); err != nil {
			return err
		}

		// reads and writes are queued separately by the gateway, the read may win
		for range 2 {
			if b, err = c.query(reg); err != nil {
				return err
			}

			if bytes.HasPrefix(b, val) {
				return nil
			}
		}
	}

	return fmt.Errorf("register %d: write not accepted, value is % x", reg, b)
}
