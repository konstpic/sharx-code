package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// mtuProbeTimeout bounds the two `ip` calls that measure one underlay path.
const mtuProbeTimeout = 3 * time.Second

// underlayOverhead is what WireGuard adds to an inner packet on the underlay.
func underlayOverhead(endpoint string) int {
	if net.ParseIP(endpoint).To4() == nil {
		return protocol.MTUOverhead6
	}
	return protocol.MTUOverhead4
}

// routeMTU reports the path MTU the kernel currently routes with towards
// endpoint, and the device of that route. iproute2 prints a route "mtu" and
// an exception learned from ICMP Packet-Too-Big alike as metrics[].mtu (the
// learned one also carries "expires"); mtu is 0 when the route has neither.
func routeMTU(ctx context.Context, endpoint string) (mtu int, dev string, err error) {
	family := "-4"
	if underlayOverhead(endpoint) == protocol.MTUOverhead6 {
		family = "-6"
	}
	out, e := command(ctx, "ip", "-j", family, "route", "get", endpoint)
	if e != nil {
		return 0, "", errors.New("route get failed")
	}
	var routes []struct {
		Dev     string `json:"dev"`
		MTU     *int   `json:"mtu"`
		Metrics []struct {
			MTU *int `json:"mtu"`
		} `json:"metrics"`
	}
	if e = json.Unmarshal([]byte(out), &routes); e != nil || len(routes) == 0 || routes[0].Dev == "" {
		return 0, "", errors.New("no route to endpoint")
	}
	r := routes[0]
	if r.MTU != nil && *r.MTU > 0 {
		return *r.MTU, r.Dev, nil
	}
	for _, m := range r.Metrics {
		if m.MTU != nil && *m.MTU > 0 {
			return *m.MTU, r.Dev, nil
		}
	}
	return 0, r.Dev, nil
}

// deviceMTU reads the MTU of one link device.
func deviceMTU(ctx context.Context, dev string) (int, error) {
	out, e := command(ctx, "ip", "-j", "link", "show", "dev", dev)
	if e != nil {
		return 0, errors.New("link show failed")
	}
	var links []struct {
		MTU int `json:"mtu"`
	}
	if e = json.Unmarshal([]byte(out), &links); e != nil || len(links) == 0 || links[0].MTU < protocol.MTUMin {
		return 0, errors.New("no device MTU")
	}
	return links[0].MTU, nil
}

// pathMTU measures the underlay path MTU towards an endpoint. It is the value
// the kernel routes with: a route metric or a learned Packet-Too-Big
// exception when there is one, else the MTU of the route device. Active DF
// probes are deliberately not part of this version; when they are added they
// plug in here as a lower bound, so callers keep using one function.
func pathMTU(ctx context.Context, endpoint string) (int, error) {
	mtu, dev, err := routeMTU(ctx, endpoint)
	if err != nil {
		return 0, err
	}
	if mtu > 0 {
		return mtu, nil
	}
	return deviceMTU(ctx, dev)
}

// autoLinkMTU derives the WireGuard MTU of one link from the underlay path
// MTU to its endpoint: path MTU minus the WireGuard overhead, clamped to
// 1280..1420.
func autoLinkMTU(ctx context.Context, endpoint string) (int, error) {
	path, err := pathMTU(ctx, endpoint)
	if err != nil {
		return 0, err
	}
	return protocol.LinkMTU(path, underlayOverhead(endpoint)), nil
}

// peerMTU is the WireGuard MTU of the device towards one peer: the configured
// value, or in auto mode the per-peer value derived from the underlay. A peer
// whose underlay cannot be measured keeps the safe default and is reported
// through mtuErrors, so the panel can show why the link stays at 1280.
// In auto mode it is called once per peer from links, so the route/link `ip`
// calls run sequentially (bounded by mtuProbeTimeout per peer). That is
// accepted for now; measuring all peers concurrently is a separate change.
func (a *Agent) peerMTU(ctx context.Context, peer string, n protocol.Node) int {
	if !a.cfg.MTUAuto {
		// Manual mode measures nothing: a reason recorded while auto was on
		// must not outlive it in the status.
		a.mtuErrors = nil
		return protocol.ClampMTU(a.cfg.MTU)
	}
	probe, cancel := context.WithTimeout(ctx, mtuProbeTimeout)
	defer cancel()
	mtu, e := autoLinkMTU(probe, n.Underlay)
	if a.mtuErrors == nil {
		a.mtuErrors = map[string]string{}
	}
	if e == nil {
		delete(a.mtuErrors, peer)
		return mtu
	}
	if a.mtuErrors[peer] != e.Error() {
		a.mtuErrors[peer] = e.Error()
		fmt.Fprintln(os.Stderr, "mesh mtu: "+peer+": "+e.Error()+"; link stays at 1280")
	}
	return protocol.MTUDefault
}
