package plugin

import (
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/evcc-io/evcc/plugin/nibegw"
	"github.com/evcc-io/evcc/util"
)

// NibeGW reads and writes registers of NIBE F-series heat pumps using a NibeGW gateway
type NibeGW struct {
	conn  *nibegw.Conn
	reg   uint16
	typ   string
	scale float64
	cache time.Duration
}

func init() {
	registry.Add("nibegw", NewNibeGWFromConfig)
}

// NewNibeGWFromConfig creates a NibeGW plugin
//
//	source: nibegw
//	host: 192.0.2.2
//	register:
//	  address: 40013
//	  decode: int16 # int8 | uint8 | int16 | uint16
//	scale: 0.1
//	cache: 1m # age at which values are refreshed
func NewNibeGWFromConfig(other map[string]any) (Plugin, error) {
	cc := struct {
		Host      string
		ReadPort  int
		WritePort int
		Register  struct {
			Address uint16
			Decode  string
		}
		Scale float64
		Cache time.Duration
	}{
		ReadPort:  9999,
		WritePort: 10000,
		Scale:     1,
		Cache:     30 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.Host == "" {
		return nil, fmt.Errorf("missing host")
	}

	if cc.Register.Address == 0 {
		return nil, fmt.Errorf("missing register address")
	}

	if cc.Scale == 0 {
		return nil, fmt.Errorf("invalid scale")
	}

	typ := strings.ToLower(cc.Register.Decode)
	if _, _, err := nibeRange(typ); err != nil {
		return nil, err
	}

	conn, err := nibegw.NewConn(util.NewLogger("nibegw"),
		net.JoinHostPort(cc.Host, strconv.Itoa(cc.ReadPort)),
		net.JoinHostPort(cc.Host, strconv.Itoa(cc.WritePort)),
	)
	if err != nil {
		return nil, err
	}

	return &NibeGW{
		conn:  conn,
		reg:   cc.Register.Address,
		typ:   typ,
		scale: cc.Scale,
		cache: cc.Cache,
	}, nil
}

func nibeRange(typ string) (int64, int64, error) {
	switch typ {
	case "int8":
		return math.MinInt8, math.MaxInt8, nil
	case "uint8":
		return 0, math.MaxUint8, nil
	case "int16":
		return math.MinInt16, math.MaxInt16, nil
	case "uint16":
		return 0, math.MaxUint16, nil
	default:
		return 0, 0, fmt.Errorf("invalid register decoding: %s", typ)
	}
}

func (p *NibeGW) get() (int64, error) {
	b, err := p.conn.Read(p.reg, p.cache)
	if err != nil {
		return 0, err
	}

	switch p.typ {
	case "int8":
		return int64(int8(b[0])), nil
	case "uint8":
		return int64(b[0]), nil
	case "int16":
		return int64(int16(uint16(b[0]) | uint16(b[1])<<8)), nil
	default:
		return int64(uint16(b[0]) | uint16(b[1])<<8), nil
	}
}

func (p *NibeGW) set(val float64) error {
	i := int64(math.Round(val / p.scale))

	lo, hi, err := nibeRange(p.typ)
	if err != nil {
		return err
	}

	if i < lo || i > hi {
		return fmt.Errorf("register %d: value out of range: %d", p.reg, i)
	}

	b := []byte{byte(i), byte(i >> 8)}
	if strings.HasSuffix(p.typ, "int8") {
		b = b[:1]
	}

	return p.conn.Write(p.reg, b)
}

var _ FloatGetter = (*NibeGW)(nil)

// FloatGetter implements plugin.FloatGetter
func (p *NibeGW) FloatGetter() (func() (float64, error), error) {
	return func() (float64, error) {
		val, err := p.get()
		return float64(val) * p.scale, err
	}, nil
}

var _ IntGetter = (*NibeGW)(nil)

// IntGetter implements plugin.IntGetter
func (p *NibeGW) IntGetter() (func() (int64, error), error) {
	return func() (int64, error) {
		val, err := p.get()
		return int64(math.Round(float64(val) * p.scale)), err
	}, nil
}

var _ FloatSetter = (*NibeGW)(nil)

// FloatSetter implements plugin.FloatSetter
func (p *NibeGW) FloatSetter(_ string) (func(float64) error, error) {
	return p.set, nil
}

var _ IntSetter = (*NibeGW)(nil)

// IntSetter implements plugin.IntSetter
func (p *NibeGW) IntSetter(_ string) (func(int64) error, error) {
	return func(val int64) error {
		return p.set(float64(val))
	}, nil
}
