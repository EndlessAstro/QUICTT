package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/daemon"
	"github.com/EndlessAstro/QUICTT/server/ndms"
	"github.com/EndlessAstro/QUICTT/server/tun"
)

// Version is injected at build time via -ldflags "-X main.Version=...".
var Version = "dev"

func main() {
	configDir := flag.String("config-dir", "/opt/etc/quictt", "configuration directory")
	listenAddr := flag.String("listen", "", "override UDP listen address (default 0.0.0.0:56000)")
	webUIAddr := flag.String("webui", "", "override Web UI address (default 0.0.0.0:2223)")
	tag := flag.String("tag", "", "Netcraze/Keenetic interface tag visible in firc (default QUICTT)")
	publicHost := flag.String("host", "", "public IP or CrazeDNS domain for quictt:// links")
	mtu := flag.Int("mtu", 0, "TUN MTU (1180..1400, default 1280)")
	noNDMS := flag.Bool("no-ndms", false, "skip Netcraze/Keenetic RCI integration (standard Linux VPS mode)")
	rciURL := flag.String("rci-url", ndms.DefaultRCIBaseURL, "NDMS local RCI URL")

	addClient := flag.String("add-client", "", "create a new client with the given name, print quictt:// URI, and exit")
	listClients := flag.Bool("list-clients", false, "list configured clients and exit")
	showURI := flag.String("show-uri", "", "print quictt:// URI for client ID and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("quictt-server %s\n", Version)
		return
	}

	store, err := config.LoadOrInit(*configDir)
	if err != nil {
		log.Fatalf("[CONFIG] %v", err)
	}
	if *listenAddr != "" || *webUIAddr != "" {
		if err := store.SetListenAddresses(*listenAddr, *webUIAddr); err != nil {
			log.Fatalf("[CONFIG] %v", err)
		}
	}
	if *publicHost != "" || *tag != "" || *mtu != 0 {
		if err := store.UpdateNetwork(*publicHost, *tag, *mtu); err != nil {
			log.Fatalf("[CONFIG] %v", err)
		}
	}

	if *addClient != "" {
		rec, err := store.AddClient(*addClient, 0)
		if err != nil {
			log.Fatalf("[CLIENT] %v", err)
		}
		uri, err := store.ClientURI(rec.ID, *publicHost, "")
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
		uri, err := store.ClientURI(*showURI, *publicHost, "")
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
	var rciClient *ndms.Client
	if !*noNDMS {
		rciClient = ndms.NewClient(*rciURL)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		spec, rciErr := rciClient.DetectAndAllocate(ctx, cfg.InterfaceTag, cfg.OpkgTunIndex)
		cancel()
		if rciErr == nil {
			spec.Address = cfg.ServerIP
			spec.Mask = cfg.SubnetMask
			rciSpec = &spec
			tunCfg.Name = spec.KernelName
			tunCfg.ManagedByNDMS = true
			log.Printf("[NDMS] allocated %s (%s) with tag %q", spec.NDMSName, spec.KernelName, spec.Tag)
		} else if errors.Is(rciErr, ndms.ErrNotNDMS) {
			log.Printf("[NDMS] RCI unavailable — running in standard Linux TUN mode (%s)", tunCfg.Name)
		} else {
			log.Printf("[NDMS] RCI warning: %v — falling back to %s", rciErr, tunCfg.Name)
		}
	}

	tunDev, err := tun.Open(tunCfg)
	if err != nil {
		log.Fatalf("[TUN] %v", err)
	}

	if rciSpec != nil && rciClient != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		actErr := rciClient.Activate(ctx, *rciSpec)
		cancel()
		if actErr != nil {
			log.Printf("[NDMS] activate %s warning: %v", rciSpec.NDMSName, actErr)
		} else {
			log.Printf("[NDMS] %s active with tag %q (ready for firc LAN interception)", rciSpec.NDMSName, rciSpec.Tag)
		}
	}

	srv, err := daemon.NewServer(store, tunDev, Version)
	if err != nil {
		_ = tunDev.Close()
		log.Fatalf("[SERVER] %v", err)
	}

	runCtx, runCancel := context.WithCancel(context.Background())
	defer runCancel()

	if err := srv.Start(runCtx); err != nil {
		_ = tunDev.Close()
		log.Fatalf("[SERVER] %v", err)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("[SYS] received %s, shutting down...", sig)
	runCancel()
	if err := srv.Stop(); err != nil {
		log.Printf("[SYS] stop error: %v", err)
	}
}
