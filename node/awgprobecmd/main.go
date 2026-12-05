// A manually started responder for an existing AmneziaWG client. No tunnel keys are used.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/konstpic/sharx-code/v2/node/amneziawg/probe"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	iface := flag.String("interface", "", "existing client tunnel interface")
	local := flag.String("listen", "", "client tunnel IP")
	gw := flag.String("worker", "", "worker tunnel IP")
	flag.Parse()
	a, e := netip.ParseAddr(*local)
	b, f := netip.ParseAddr(*gw)
	if e != nil || f != nil || *iface == "" {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := probe.Serve(ctx, *iface, a, b); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "Could not run the tunnel-bound diagnostic responder.")
		os.Exit(1)
	}
}
