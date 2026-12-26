// Package stream relays the library's streams and pictures: the browser gets
// sealed, short-lived references instead of addresses that hold the key.
package stream

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/antresol-app/antresol/addonkit"
)

// NewHTTP is the client of everything fetched on the library's word: it never
// dials the home network (nor link-local, metadata and the like). The one
// exception is allow(), the host:port the admin's own link names, which may
// be on the LAN: what an admin pointed at on purpose.
func NewHTTP(allow func() string) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, // a proxy would connect on our behalf and dodge the check
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, addonkit.ErrBlocked
			}
			ips := []netip.Addr{}
			if ip, err := netip.ParseAddr(host); err == nil {
				ips = append(ips, ip)
			} else if ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
				return nil, err
			}
			lan := allow != nil && strings.EqualFold(addr, allow())
			last := error(addonkit.ErrBlocked)
			for _, ip := range ips {
				switch addonkit.ClassifyAddr(ip.Unmap()) {
				case addonkit.AddrPublic:
				case addonkit.AddrLAN:
					if !lan {
						continue
					}
				default:
					continue
				}
				// the address checked is the address dialled
				c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return c, nil
				}
				last = err
			}
			return nil, last
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// every hop is checked at the dial all the same
			if len(via) > 5 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.User != nil {
				return addonkit.ErrBlocked
			}
			req.Header.Del("Referer") // the previous address holds the key
			return nil
		},
	}
}
