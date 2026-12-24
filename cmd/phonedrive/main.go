package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"phonedrive/internal/adb"
	"phonedrive/internal/agent"
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func run() error {
	command := "run"
	args := os.Args[1:]
	if len(args) > 0 {
		command = args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet("phonedrive "+command, flag.ContinueOnError)
	cfg := agent.Config{}
	parentPID := flags.Int("parent-pid", 0, "stop if the owning app exits (internal)")
	flags.StringVar(&cfg.StateDir, "state-dir", agent.DefaultStateDir(), "private local service directory")
	flags.StringVar(&cfg.ADBPath, "adb", "", "path to adb")
	flags.BoolVar(&cfg.NoMount, "no-mount", false, "serve without mounting (development)")
	flags.BoolVar(&cfg.ExternalMount, "external-mount", false, "the owning sandboxed app mounts volumes itself (internal)")
	flags.BoolVar(&cfg.Wireless, "wireless", false, "also expose already paired wireless ADB devices")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch command {
	case "version":
		fmt.Println(agent.Version)
		return nil
	case "run":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if *parentPID > 1 {
			go func() {
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for {
					if os.Getppid() != *parentPID {
						cancel()
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			}()
		}
		return agent.Run(ctx, cfg)
	case "status":
		s, err := agent.ReadState(cfg.StateDir)
		if err != nil {
			return err
		}
		for _, m := range s.Mounts {
			m.URL = ""
		}
		return json.NewEncoder(os.Stdout).Encode(s)
	case "probe":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		devices, err := (adb.Client{}).Devices(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(devices)
	default:
		return fmt.Errorf("usage: phonedrive [run|status|probe|version] [--state-dir path] [--adb path]")
	}
}
