// The GPU Usage agent sends how busy each GPU is to Home Assistant.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

const (
	defaultInterval = 10
	minInterval     = 2
	maxInterval     = 300
)

const usage = `GPU Usage agent %s

  gpu-usage-agent check                    show the GPUs and their usage now
  gpu-usage-agent install --url ADDRESS    send usage to Home Assistant, also after a restart
  gpu-usage-agent uninstall                stop and remove the agent

Options for install:
  --interval SECONDS   time between reports, %d to %d (default %d)
  --auto-update=false  don't update the agent together with the integration
  --force              install even if Home Assistant can't be reached now
`

func main() {
	if len(os.Args) < 2 {
		fmt.Printf(usage, version, minInterval, maxInterval, defaultInterval)
		return
	}
	var err error
	switch os.Args[1] {
	case "check":
		err = check()
	case "install":
		err = install(os.Args[2:])
	case "uninstall":
		if err = needAdmin(); err == nil {
			err = removeService()
		}
		if err == nil {
			fmt.Println("The agent is removed. Delete the computer in Home Assistant under Settings > Devices & services > GPU Usage.")
		}
	case "run":
		err = runService(runAgent)
	case "version", "--version":
		fmt.Println(version)
	default:
		fmt.Printf(usage, version, minInterval, maxInterval, defaultInterval)
		os.Exit(2)
	}
	if errors.Is(err, errRestart) {
		log.Print(err)
		os.Exit(0) // the system starts it again
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

// readOnce reads twice, a second apart, because usage is measured over time.
func readOnce(ctx context.Context) ([]GPU, error) {
	r := newReader()
	r.Read(ctx)
	time.Sleep(time.Second)
	return r.Read(ctx)
}

func check() error {
	gpus, err := readOnce(context.Background())
	printGPUs(gpus)
	if note := readerNote(); note != "" {
		fmt.Println("Note:", note)
	}
	return err
}

func printGPUs(gpus []GPU) {
	if len(gpus) == 0 {
		fmt.Println("No GPUs found.")
	}
	for _, g := range gpus {
		value := "can't be read"
		if g.Usage != nil {
			value = fmt.Sprintf("%.1f%%", *g.Usage)
		}
		fmt.Printf("%s: %s\n", g.Name, value)
	}
}

func newReport(c Config, gpus []GPU) Report {
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	if name == "" {
		name = "Computer"
	}
	if gpus == nil {
		gpus = []GPU{}
	}
	return Report{Version: 1, Agent: version, HostID: c.HostID, Hostname: name, OS: runtime.GOOS, Interval: c.Interval, GPUs: gpus}
}

func install(args []string) error {
	flags := flag.NewFlagSet("install", flag.ExitOnError)
	address := flags.String("url", "", "address from the GPU Usage integration")
	interval := flags.Int("interval", 0, "seconds between reports")
	force := flags.Bool("force", false, "install even if Home Assistant can't be reached")
	autoUpdate := flags.Bool("auto-update", true, "update the agent together with the integration")
	flags.Parse(args)
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected %q", flags.Arg(0))
	}
	if err := needAdmin(); err != nil {
		return err
	}
	// Installing again keeps what isn't given, so the computer stays the same one
	c, err := loadConfig()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Println("Replacing the old settings:", err)
	}
	if *address != "" {
		c.URL = *address
	}
	if c.URL == "" {
		return errors.New("add --url and the address that the GPU Usage integration shows")
	}
	if c.URL, err = checkAddress(c.URL); err != nil {
		return err
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "auto-update" {
			c.NoUpdate = !*autoUpdate
		}
	})
	if c.HostID == "" {
		c.HostID = newHostID()
	}
	if *interval != 0 {
		c.Interval = *interval
	} else if c.Interval == 0 {
		c.Interval = defaultInterval
	}
	if c.Interval < minInterval || c.Interval > maxInterval {
		return fmt.Errorf("--interval must be from %d to %d", minInterval, maxInterval)
	}
	gpus, err := readOnce(context.Background())
	if err != nil {
		fmt.Println("Problem reading the GPUs:", err)
	}
	printGPUs(gpus)
	if _, err := send(context.Background(), c.URL, newReport(c, gpus)); err != nil {
		if !*force {
			return fmt.Errorf("%w\nNothing was installed. Add --force to install anyway", err)
		}
		fmt.Println("Warning:", err)
	}
	for _, path := range updateFiles() {
		os.Remove(path) // an earlier update doesn't matter anymore
	}
	if err := installService(c); err != nil {
		return err
	}
	fmt.Println("Installed. The agent is running and starts with this computer.")
	return nil
}

// runAgent reports until ctx ends. It logs problems once, not every time.
func runAgent(ctx context.Context) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	log.Printf("GPU Usage agent %s started, reporting every %d seconds", version, c.Interval)
	updates := newUpdater()
	if err := updates.started(); err != nil {
		if errors.Is(err, errRestart) {
			return err
		}
		log.Print("Updates: ", err)
	}
	start := time.Now()
	reader := newReader()
	var lastRead, lastSend string
	note := func(last *string, what string, err error) {
		text := ""
		if err != nil {
			text = err.Error()
		}
		if text != *last {
			if text == "" {
				text = "working again"
			}
			log.Printf("%s: %s", what, text)
		}
		if err == nil {
			*last = ""
		} else {
			*last = err.Error()
		}
	}
	reader.Read(ctx)
	wait := time.Second
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = time.Duration(c.Interval) * time.Second
		gpus, err := reader.Read(ctx)
		if ctx.Err() != nil {
			return nil
		}
		note(&lastRead, "Reading GPUs", err)
		wanted, err := send(ctx, c.URL, newReport(c, gpus))
		if ctx.Err() != nil {
			return nil
		}
		note(&lastSend, "Sending", err)
		// Long enough to notice a version that stops soon after it starts
		if time.Since(start) > time.Minute {
			updates.confirm()
			if !c.NoUpdate {
				if err := updates.update(ctx, wanted); errors.Is(err, errRestart) {
					return err
				} else if err != nil && ctx.Err() == nil {
					log.Print("Updating didn't work, trying again in an hour: ", err)
				}
			}
		}
	}
}

func runInForeground(run func(context.Context) error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx)
}
