package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/EndlessAstro/QUICTT/server/api"
	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/daemon"
	"github.com/EndlessAstro/QUICTT/server/firewall"
	"github.com/EndlessAstro/QUICTT/server/ndms"
	"github.com/EndlessAstro/QUICTT/server/tun"
)

// Version is injected at build time via -ldflags "-X main.Version=...".
var Version = "dev"

// vkLinkFlag accepts -vk-link more than once and joins the values with
// newlines so the profile validator can reject anything that is not the VK
// Teams marker. Only "vkteams" is valid now: VK disabled anonymous call joins.
type vkLinkFlag []string

func (v *vkLinkFlag) String() string { return strings.Join(*v, ",") }

func (v *vkLinkFlag) Set(value string) error {
	if value = strings.TrimSpace(value); value != "" {
		*v = append(*v, value)
	}
	return nil
}

func (v vkLinkFlag) joined() string { return strings.Join(v, "\n") }

func main() {
	configDir := flag.String("config-dir", "/opt/etc/quictt", "configuration directory")
	listenAddr := flag.String("listen", "", "override UDP listen address (default 0.0.0.0:56000)")
	webUIAddr := flag.String("webui", "", "override Web UI address or 'off' to disable (default 0.0.0.0:2223)")
	tag := flag.String("tag", "", "OpkgTun interface description tag in router RCI (default QUICTT)")
	publicHost := flag.String("host", "", "public IP or DDNS domain for quictt:// links")
	mtu := flag.Int("mtu", 0, "TUN MTU (1180..1400, default 1280)")
	noNDMS := flag.Bool("no-ndms", false, "skip router RCI OpkgTun integration (standard Linux TUN mode)")
	noRCI := flag.Bool("no-rci", false, "alias for -no-ndms: skip router RCI integration (standard Linux TUN mode)")
	memoryTUN := flag.Bool("memory-tun", false, "use in-memory virtual TUN (for local development and smoke tests)")
	noFirewall := flag.Bool("no-firewall", false, "do not try to open the UDP port in the host firewall")
	rciURL := flag.String("rci-url", ndms.DefaultRCIBaseURL, "router local RCI HTTP URL")

	addClient := flag.String("add-client", "", "create a new client with the given name, print quictt:// URI, and exit")
	listClients := flag.Bool("list-clients", false, "list configured clients and exit")
	showURI := flag.String("show-uri", "", "print quictt:// URI for client ID and exit")
	var vkLinks vkLinkFlag
	flag.Var(&vkLinks, "vk-link", "VK mode for generated quictt:// profiles; only \"vkteams\" (VK Teams, client mints its own call) is accepted — VK disabled anonymous call links")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	vkLink := vkLinks.joined()

	if *showVersion {
		fmt.Printf("quictt-server %s\n", Version)
		return
	}

	logBuf := api.NewLogBuffer(250)
	log.SetOutput(io.MultiWriter(os.Stderr, logBuf))

	store, err := config.LoadOrInit(*configDir)
	if err != nil {
		log.Fatalf("[CONFIG] %v", err)
	}
	overrideWebUI := *webUIAddr
	disableWebUI := strings.EqualFold(strings.TrimSpace(overrideWebUI), "off")
	if disableWebUI {
		overrideWebUI = ""
	}
	if *listenAddr != "" || overrideWebUI != "" {
		if err := store.SetListenAddresses(*listenAddr, overrideWebUI); err != nil {
			log.Fatalf("[CONFIG] %v", err)
		}
	}
	if *publicHost != "" || *tag != "" || *mtu != 0 {
		if err := store.UpdateNetwork(*publicHost, *tag, *mtu); err != nil {
			log.Fatalf("[CONFIG] %v", err)
		}
	}

	var rciClient *ndms.Client
	if !*noNDMS && !*noRCI {
		rciClient = ndms.NewClient(*rciURL)
	}
	if curCfg := store.Config(); curCfg.PublicHost == "" || curCfg.PublicHost == "203.0.113.10" {
		if !*memoryTUN {
			detCtx, detCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if detected, detErr := ndms.DetectPublicHost(detCtx, rciClient, nil); detErr == nil && detected.PublicHost != "" {
				if err := store.UpdateNetwork(detected.PublicHost, "", 0); err == nil {
					log.Printf("[NET] auto-detected public host: %s (source=%s)", detected.PublicHost, detected.Source)
				}
			}
			detCancel()
		}
	}

	if *addClient != "" {
		rec, err := store.AddClient(*addClient, 0, vkLink)
		if err != nil {
			log.Fatalf("[CLIENT] %v", err)
		}
		uri, err := store.ClientURI(rec.ID, *publicHost, "", vkLink)
		if err != nil {
			log.Fatalf("[CLIENT] %v", err)
		}
		fmt.Printf("Client created:\n  ID:   %s\n  Name: %s\n  IP:   %s\n  URI:  %s\n",
			rec.ID, rec.Name, rec.AssignedIP, uri)
		return
	}

	if *listClients {
		clients := store.ListClients()
		if len(clients) == 0 {
			fmt.Println("No clients configured yet. Run with -add-client \"MyPhone\" to create one.")
			return
		}
		for _, c := range clients {
			fmt.Printf("%s\t%s\t%s\tdisabled=%v\ttx=%d\trx=%d\n",
				c.ID, c.Name, c.AssignedIP, c.Disabled, c.TxBytes, c.RxBytes)
		}
		return
	}

	if *showURI != "" {
		uri, err := store.ClientURI(*showURI, *publicHost, "", vkLink)
		if err != nil {
			log.Fatalf("[CLIENT] %v", err)
		}
		fmt.Println(uri)
		return
	}

	cfg := store.Config()
	tunCfg := tun.Config{
		Name:    "quictt0",
		Address: cfg.ServerIP,
		CIDR:    fmt.Sprintf("%s/24", cfg.ServerIP),
		MTU:     cfg.MTU,
	}

	var rciSpec *ndms.OpkgTunSpec
	if !*noNDMS && !*noRCI && !*memoryTUN && rciClient != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		spec, rciErr := rciClient.DetectAndAllocate(ctx, cfg.InterfaceTag, cfg.OpkgTunIndex)
		cancel()
		if rciErr == nil {
			spec.Address = cfg.ServerIP
			spec.Mask = cfg.SubnetMask
			spec.MTU = cfg.MTU
			rciSpec = &spec
			tunCfg.Name = spec.KernelName
			tunCfg.ManagedByNDMS = true
			log.Printf("[NDMS] allocated %s (%s) with tag %q", spec.NDMSName, spec.KernelName, spec.Tag)

			// Activate OpkgTunX in NDMS BEFORE opening /dev/net/tun so NDMS creates the record
			// cleanly while the kernel device does not yet exist (F569).
			actCtx, actCancel := context.WithTimeout(context.Background(), 8*time.Second)
			actErr := rciClient.Activate(actCtx, *rciSpec)
			actCancel()
			if actErr != nil {
				log.Printf("[NDMS] activate %s warning: %v", rciSpec.NDMSName, actErr)
			} else {
				log.Printf("[NDMS] %s active with tag %q", rciSpec.NDMSName, rciSpec.Tag)
			}
		} else if errors.Is(rciErr, ndms.ErrNotNDMS) {
			log.Printf("[NDMS] RCI unavailable — running in standard Linux TUN mode (%s)", tunCfg.Name)
		} else {
			log.Printf("[NDMS] RCI warning: %v — falling back to %s", rciErr, tunCfg.Name)
		}
	}

	var tunDev tun.Device
	if *memoryTUN {
		tunDev = tun.NewMemoryDevice("memtun0", cfg.MTU)
		log.Printf("[TUN] running with in-memory virtual TUN device (memtun0)")
	} else {
		tunDev, err = tun.Open(tunCfg)
		if err != nil {
			log.Fatalf("[TUN] %v", err)
		}
	}
	srv, err := daemon.NewServer(store, tunDev, Version)
	if err != nil {
		_ = tunDev.Close()
		log.Fatalf("[SERVER] %v", err)
	}
	if !*memoryTUN && !*noFirewall {
		applyFirewall(cfg.ListenAddr, srv)
	} else if *noFirewall {
		srv.DisableFirewallWatch()
	}

	runCtx, runCancel := context.WithCancel(context.Background())
	defer runCancel()

	if err := srv.Start(runCtx); err != nil {
		_ = tunDev.Close()
		log.Fatalf("[SERVER] %v", err)
	}
	if !*memoryTUN && !*noFirewall {
		applyWebFirewall(cfg.WebUIAddr, srv)
	} else if *noFirewall {
		srv.DisableFirewallWatch()
	}

	var webSrv *api.Server
	if !disableWebUI {
		var tagUpdater api.TagUpdater
		ndmsName := ""
		ndmsManaged := false
		if rciSpec != nil && rciClient != nil {
			tagUpdater = rciClient
			ndmsName = rciSpec.NDMSName
			ndmsManaged = true
		}
		webSrv, err = api.NewServer(store, srv, logBuf, tagUpdater, api.RuntimeInfo{
			Version:     Version,
			StartTime:   time.Now(),
			TUNName:     tunDev.Name(),
			NDMSName:    ndmsName,
			NDMSManaged: ndmsManaged,
			DetectPublicHost: func(ctx context.Context) (ndms.DetectedHost, error) {
				return ndms.DetectPublicHost(ctx, rciClient, nil)
			},
		})
		if err != nil {
			log.Printf("[API] init warning: %v", err)
		} else if err := webSrv.Start(); err != nil {
			log.Printf("[API] listen warning on %s: %v", cfg.WebUIAddr, err)
			webSrv = nil
		}
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("[SYS] received %s, shutting down...", sig)
	runCancel()

	if webSrv != nil {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := webSrv.Shutdown(shutCtx); err != nil {
			log.Printf("[API] shutdown error: %v", err)
		}
		shutCancel()
	}
	if err := srv.Stop(); err != nil {
		log.Printf("[SYS] stop error: %v", err)
	}
}

// applyFirewall opens the UDP tunnel port in the host firewall.
//
// On an Entware router the NDMS netfilter hook does much more than open the
// port (NAT, forwarding, DNS DNAT, MSS clamping), so it is run first when
// present. Afterwards the portable backend runs as well: it is idempotent and
// covers the common case where the hook's PATH cannot find /opt/sbin/iptables.
// On a plain VPS the hook is absent and only the portable backend runs.
//
// The rule is not guaranteed to survive: awg-manager and NDMS rebuild the INPUT
// chain on reload and drop foreign rules. The daemon therefore keeps watching
// the port and re-applies the rule when it disappears.
func applyFirewall(listenAddr string, srv *daemon.Server) {
	port := listenPort(listenAddr)

	const hookPath = "/opt/etc/ndm/netfilter.d/100-quictt.sh"
	if st, statErr := os.Stat(hookPath); statErr == nil && !st.IsDir() {
		cmd := exec.Command(hookPath)
		cmd.Env = append(os.Environ(), "type=iptables")
		if out, hookErr := cmd.CombinedOutput(); hookErr != nil {
			log.Printf("[NETFILTER] hook warning: %v (%s)", hookErr, strings.TrimSpace(string(out)))
		} else {
			log.Printf("[NETFILTER] applied firewall/NAT rules via %s", hookPath)
		}
	}

	if port <= 0 {
		log.Printf("[FIREWALL] could not parse UDP port from listen address %q; open it manually", listenAddr)
		return
	}
	results, state := firewall.EnsurePort(port)
	for _, r := range results {
		switch {
		case r.Applied:
			log.Printf("[FIREWALL] %s: %s", r.Backend, r.Detail)
		case r.Detail == "not installed", r.Detail == "inactive", r.Detail == "not running":
			// Expected on hosts that do not use this backend.
		default:
			log.Printf("[FIREWALL] %s: %s", r.Backend, r.Detail)
		}
	}
	if !firewall.AnyApplied(results) {
		log.Printf("[FIREWALL] no local rule was applied for udp/%d. If clients time out, open UDP %d in your cloud provider's security group / firewall panel", port, port)
	}
	log.Printf("[FIREWALL] udp/%d rule check: present=%v checked=%v (%s)", port, state.Present, state.Checked, state.Detail)
	if srv != nil {
		srv.StartFirewallWatch(port)
	}
}

// applyWebFirewall opens the Web UI TCP port and starts its watchdog.
//
// The panel lives on 0.0.0.0:2223 by default. NDMS and awg-manager rebuild the
// INPUT chain on reload and drop every foreign rule, TCP included, so the UI
// can silently become unreachable while the daemon keeps serving on
// 127.0.0.1. The watchdog restores the rule within one interval.
func applyWebFirewall(webUIAddr string, srv *daemon.Server) {
	port := listenPort(webUIAddr)
	if port <= 0 {
		log.Printf("[FIREWALL] could not parse Web UI port from %q; open tcp/%d manually", webUIAddr, port)
		return
	}
	results, state := firewall.EnsureTCPPort(port)
	for _, r := range results {
		switch {
		case r.Applied:
			log.Printf("[FIREWALL] %s", r.Detail)
		case r.Detail == "not installed", r.Detail == "inactive", r.Detail == "not running":
			// Expected on hosts that do not use this backend.
		default:
			log.Printf("[FIREWALL] %s: %s", r.Backend, r.Detail)
		}
	}
	if !firewall.AnyApplied(results) {
		log.Printf("[FIREWALL] no local rule was applied for tcp/%d. If the Web UI is unreachable from the LAN, open TCP %d in the router's own panel or your cloud provider's firewall", port, port)
	}
	log.Printf("[FIREWALL] tcp/%d (Web UI) rule check: present=%v checked=%v (%s)", port, state.Present, state.Checked, state.Detail)
	if srv != nil {
		srv.StartWebFirewallWatch(port)
	}
}

// listenPort extracts the numeric UDP port from a listen address.
func listenPort(addr string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return 0
	}
	return port
}
