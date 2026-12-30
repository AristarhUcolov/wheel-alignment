package phone

import (
	"bytes"
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/live"
)

// TestAddressFollowsTheNetwork: the program starts with the computer, the Wi-Fi
// is joined later, and in the yard the laptop goes over to the phone's hotspot.
// The address and the code follow without switching access off and on.
func TestAddressFollowsTheNetwork(t *testing.T) {
	l := testLink(t, t.TempDir())
	var now []lanAddr
	l.nets = func() []lanAddr { return now }
	if err := l.Enable(); err != nil {
		t.Fatal(err)
	}
	if a := l.Info().Addresses; a == nil || len(a) != 0 {
		t.Errorf("no network: %+v", a)
	}
	for _, host := range []string{"192.168.1.5", "172.20.10.2"} {
		now = []lanAddr{{IP: net.ParseIP(host), Net: "Беспроводная сеть"}}
		a := l.Info().Addresses
		if len(a) != 1 || !strings.HasPrefix(a[0].URL, "https://"+host+":") || a[0].Net != "Беспроводная сеть" || !strings.Contains(a[0].QRSVG, "<svg") {
			t.Errorf("on %s: %+v", host, a)
		}
	}
}

// TestLikelyFirst: the code on the screen has to lead to a network the phone can
// be on, not to the inside of a virtual machine or the far end of a VPN.
func TestLikelyFirst(t *testing.T) {
	const up = net.FlagUp | net.FlagBroadcast | net.FlagMulticast
	at := func(name, mac, ip string, f net.Flags) netAddr {
		hw, _ := net.ParseMAC(mac)
		return netAddr{net.Interface{Name: name, HardwareAddr: hw, Flags: f}, net.ParseIP(ip)}
	}
	got := likelyFirst([]netAddr{
		at("Ethernet 2", "0a:00:27:00:00:10", "192.168.56.1", up),
		at("VMware Network Adapter VMnet8", "00:50:56:c0:00:08", "192.168.119.1", up),
		at("vEthernet (WSL)", "00:15:5d:3a:10:01", "172.29.64.1", up),
		at("AmneziaVPN", "", "10.8.1.3", up|net.FlagPointToPoint),
		at("Подключение по локальной сети", "00:ff:12:34:56:78", "192.168.77.6", up),
		at("Ethernet", "fc:45:96:01:02:03", "169.254.10.20", up),
		at("Radmin VPN", "02:50:41:00:00:01", "26.14.15.16", up),
		at("Ethernet", "fc:45:96:01:02:03", "10.0.0.7", up),
		at("Беспроводная сеть", "14:ab:c5:01:02:03", "fe80::1", up),
		at("Беспроводная сеть", "14:ab:c5:01:02:03", "192.168.0.57", up),
		at("vEthernet (Внешний)", "fc:45:96:01:02:04", "192.168.0.58", up),
	})
	var order []string
	for _, a := range got {
		order = append(order, a.IP.String())
	}
	want := []string{"192.168.0.57", "192.168.0.58", "10.0.0.7", "192.168.56.1", "192.168.119.1", "172.29.64.1", "10.8.1.3", "192.168.77.6", "26.14.15.16"}
	if !slices.Equal(order, want) {
		t.Errorf("order\n %v, want\n %v", order, want)
	}
	if got[0].Net != "Беспроводная сеть" {
		t.Errorf("the connection is called %q", got[0].Net)
	}
}

// TestCertificateStays: a phone's browser remembers the certificate its owner
// has accepted. After a restart, and whatever other networks have come or gone,
// the same address must show the same one, or the page left open on the phone
// would be refused.
func TestCertificateStays(t *testing.T) {
	dir := t.TempDir()
	first := phoneGets(t, dir)
	if _, err := (&certs{dir: filepath.Join(dir, "tls")}).of(net.ParseIP("10.8.1.3")); err != nil { // a VPN was on
		t.Fatal(err)
	}
	if !bytes.Equal(first, phoneGets(t, dir)) {
		t.Error("the certificate changed over a restart")
	}
}

// phoneGets switches access on, comes to the port as a phone does and returns
// the certificate it is shown.
func phoneGets(t *testing.T, dir string) []byte {
	t.Helper()
	l := NewLink(live.NewHub(), dir)
	var port string
	l.listen = func(network, addr string) (net.Listener, error) {
		ln, err := loopback(network, addr)
		if err == nil {
			port = ln.Addr().String()
		}
		return ln, err
	}
	if err := l.Enable(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", port, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	x := c.ConnectionState().PeerCertificates[0]
	if err := x.VerifyHostname("127.0.0.1"); err != nil {
		t.Error(err)
	}
	return x.Raw
}

// TestCertificateOfAnEarlierVersion: it was one for all addresses of the time.
// The phones that know it keep it; an address it does not name gets its own.
func TestCertificateOfAnEarlierVersion(t *testing.T) {
	dir := t.TempDir()
	home, hotspot := net.ParseIP("192.168.1.5"), net.ParseIP("192.168.43.7")
	b, err := newCert(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"phone-cert.pem", "phone-key.pem"} {
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old, err := tls.X509KeyPair(b, b)
	if err != nil {
		t.Fatal(err)
	}
	cs := &certs{dir: dir}
	if c, err := cs.of(home); err != nil || !bytes.Equal(c.Certificate[0], old.Certificate[0]) {
		t.Errorf("the phones' known certificate was replaced (%v)", err)
	}
	c, err := cs.of(hotspot)
	if err != nil || !usable(*c, hotspot) || bytes.Equal(c.Certificate[0], old.Certificate[0]) {
		t.Errorf("a new address got a certificate that does not name it (%v)", err)
	}
	if again, err := (&certs{dir: dir}).of(hotspot); err != nil || !bytes.Equal(again.Certificate[0], c.Certificate[0]) {
		t.Errorf("the new address's certificate was not kept (%v)", err)
	}
}

// TestLinkWithoutFolder: with nowhere to keep things, nothing is left where the
// program happens to stand.
func TestLinkWithoutFolder(t *testing.T) {
	phoneGets(t, "")
	if _, err := os.Stat("tls"); err == nil {
		t.Error("a certificate was left in the working folder")
	}
}
