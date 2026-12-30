package phone

import (
	"bytes"
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// certs keeps the certificates of this computer's addresses.
//
// Browsers expose a phone's motion sensors only to pages served over HTTPS.
// A program on a garage laptop has no domain and no certificate authority, so
// it makes its own certificates: the phone's browser warns once, the person
// taps through, and the sensors work.
//
// What the browser remembers is the certificate accepted for that address, so
// every address has one of its own, kept between runs. One for all of them
// would have to be remade with every VPN switched on and every virtual machine
// started, and a page left open on a phone would be refused without a word.
type certs struct {
	dir string // "" keeps them in memory only

	mu   sync.Mutex
	made map[string]*tls.Certificate // by address
}

// forConn picks the certificate by the address the phone has come to.
func (cs *certs) forConn(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	ip := net.IPv4(127, 0, 0, 1)
	if a, ok := h.Conn.LocalAddr().(*net.TCPAddr); ok {
		ip = a.IP
	}
	return cs.of(ip)
}

// of returns the certificate of one address, making it if there is none yet or
// the one there is has all but expired.
func (cs *certs) of(ip net.IP) (*tls.Certificate, error) {
	name := strings.ReplaceAll(ip.String(), ":", "-") // an IPv6 address is no name for a file
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if c := cs.made[name]; c != nil && usable(*c, ip) {
		return c, nil
	}
	c, err := cs.load(name, ip)
	if err != nil {
		return nil, err
	}
	if cs.made == nil {
		cs.made = map[string]*tls.Certificate{}
	}
	cs.made[name] = c
	return c, nil
}

func (cs *certs) load(name string, ip net.IP) (*tls.Certificate, error) {
	own := filepath.Join(cs.dir, name+".pem")
	if cs.dir != "" {
		// Versions before 2.5 had one certificate for all addresses. The
		// phones that have accepted it go on with it.
		for _, f := range [][2]string{{own, own}, {filepath.Join(cs.dir, "phone-cert.pem"), filepath.Join(cs.dir, "phone-key.pem")}} {
			if c, err := tls.LoadX509KeyPair(f[0], f[1]); err == nil && usable(c, ip) {
				return &c, nil
			}
		}
	}
	b, err := newCert(ip)
	if err != nil {
		return nil, err
	}
	if cs.dir != "" && os.MkdirAll(cs.dir, 0o700) == nil {
		// Failing to save only means a new warning next time; not fatal.
		_ = os.WriteFile(own, b, 0o600)
	}
	c, err := tls.X509KeyPair(b, b)
	return &c, err
}

// newCert makes a certificate for one address and returns it with its key, as
// they are kept in a file. The computer's name is not in it: phones come by
// the address, and a name such as «Иван-ПК», which Russian Windows gives by
// itself, cannot be written into a certificate at all.
func newCert(ip net.IP) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Сход-развал — открытый стенд", Organization: []string{"wheelalign"}},
		NotBefore:    time.Now().AddDate(0, 0, -7), // a garage laptop's clock, or its time zone, may be out
		NotAfter:     time.Now().AddDate(2, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{ip},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&b, &pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	return b.Bytes(), nil
}

// usable reports whether a certificate names the address and is not near its
// end.
func usable(c tls.Certificate, ip net.IP) bool {
	if len(c.Certificate) == 0 {
		return false
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	return err == nil && time.Until(x.NotAfter) > 30*24*time.Hour && slices.ContainsFunc(x.IPAddresses, ip.Equal)
}

// lanAddr is an address of this computer on one of its networks.
type lanAddr struct {
	IP  net.IP
	Net string // the connection, as the system names it
}

// lanAddrs lists the addresses a phone may reach this computer by, the most
// likely first.
func lanAddrs() []lanAddr {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var found []netAddr
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				found = append(found, netAddr{ifc, ipn.IP})
			}
		}
	}
	return likelyFirst(found)
}

// netAddr is an address and the network card it belongs to.
type netAddr struct {
	ifc net.Interface
	ip  net.IP
}

// likelyFirst keeps the addresses a phone's browser can open and puts first
// those it can most likely reach: a home router and a phone's own hotspot
// mostly give out 192.168.x.x, and what belongs to a virtual machine or a VPN
// is no way in for a phone.
func likelyFirst(found []netAddr) []lanAddr {
	rank := func(a netAddr) int {
		switch ip := a.ip.To4(); {
		case virtual(a.ifc):
			return 3
		case !ip.IsPrivate():
			return 2
		case ip[0] != 192:
			return 1
		}
		return 0
	}
	found = slices.DeleteFunc(slices.Clone(found), func(a netAddr) bool {
		return a.ip.To4() == nil || a.ip.IsLinkLocalUnicast()
	})
	slices.SortStableFunc(found, func(a, b netAddr) int { return cmp.Compare(rank(a), rank(b)) })
	out := make([]lanAddr, len(found))
	for i, a := range found {
		out[i] = lanAddr{IP: a.ip.To4(), Net: a.ifc.Name}
	}
	return out
}

// virtual reports whether a network lives inside this computer or behind a VPN.
// Its address does not tell: VirtualBox, VMware and some VPNs give out the same
// 192.168.x.x as home routers. The number of the network card does — such
// programs put their own into it, and a tunnel has none — and so may the name.
func virtual(ifc net.Interface) bool {
	mac := ifc.HardwareAddr
	if ifc.Flags&net.FlagPointToPoint != 0 || len(mac) == 0 {
		return true
	}
	for _, maker := range [][]byte{
		{0x0a, 0x00, 0x27}, // VirtualBox
		{0x00, 0x50, 0x56}, // VMware
		{0x00, 0x15, 0x5d}, // Hyper-V, WSL
		{0x00, 0x1c, 0x42}, // Parallels
		{0x02, 0x42},       // Docker
		{0x00, 0xff},       // OpenVPN and other TAP adapters
	} {
		if bytes.HasPrefix(mac, maker) {
			return true
		}
	}
	name := strings.ToLower(ifc.Name)
	for _, s := range []string{"virtualbox", "vmware", "docker", "virbr", "vpn", "hamachi", "zerotier", "tailscale", "wireguard"} {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}
