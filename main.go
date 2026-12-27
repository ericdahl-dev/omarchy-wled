// Command omarchy-wled syncs Omarchy accent/wallpaper color to a WLED device.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ericdahl-dev/omarchy-wled/internal/config"
	"github.com/ericdahl-dev/omarchy-wled/internal/daemon"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
)

// version is set at link time: go build -ldflags "-X main.version=v1.2.3"
var version = "dev"

// cliOpts holds parsed flags and positional args after parseArgs.
type cliOpts struct {
	settings     config.Settings
	gradientFlag bool // -gradient was given on the command line
	once         bool
	showVersion  bool
}

// parseArgs applies argv on top of the saved settings.
func parseArgs(args []string, saved config.Settings, output io.Writer) (*cliOpts, error) {
	fs := flag.NewFlagSet("omarchy-wled", flag.ContinueOnError)
	fs.SetOutput(output)

	opts := &cliOpts{settings: saved}
	set := &opts.settings
	fs.BoolVar(&opts.showVersion, "v", false, "Print version and exit")
	fs.BoolVar(&opts.showVersion, "version", false, "Print version and exit")

	fs.StringVar(&set.Source, "source", set.Source,
		"Color source: accent (default), fg (foreground), or bg (wallpaper average)")
	fs.IntVar(&set.Brightness, "brightness", set.Brightness,
		"LED brightness 0-255 (default 255)")
	fs.Float64Var(&set.Saturation, "saturation", set.Saturation,
		"Saturation multiplier (0.0=greyscale, 1.0=unchanged, >1.0=boost;\n"+
			"-1 = default: 1.2 for accent, 1.0 for fg/bg)")
	fs.BoolVar(&set.Gradient, "gradient", set.Gradient,
		"Wallpaper per-column strip (spatial fade via seg.i; requires -source bg; see -gradient-sample)")
	fs.IntVar(&set.GradientLEDs, "gradient-leds", set.GradientLEDs,
		"LED count for spatial fade (0 = fetch from WLED /json/info)")
	fs.StringVar(&set.GradientSample, "gradient-sample", set.GradientSample,
		"Wallpaper gradient sampling: average (full-height column avg) or row (single scanline)")
	fs.IntVar(&set.GradientRow, "gradient-row", set.GradientRow,
		"With gradient-sample=row: vertical position 0–100 (0=top, 100=bottom)")
	fs.BoolVar(&opts.once, "once", false, "Send current color once and exit (no watching)")
	fs.Usage = func() {
		fmt.Fprintf(output, "Usage: omarchy-wled [options] [WLED_IP]\n")
		fmt.Fprintf(output, "   or: omarchy-wled tui\n\nOptions:\n")
		fs.PrintDefaults()
	}

	// flag stops at the first positional, so parse again after the IP to accept flags on either side.
	for sawIP := false; ; sawIP = true {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		if sawIP {
			err := fmt.Errorf("unexpected argument %q", fs.Arg(0))
			fmt.Fprintf(output, "error: %v\n", err)
			return nil, err
		}
		set.IP = fs.Arg(0)
		args = fs.Args()[1:]
	}

	fs.Visit(func(f *flag.Flag) {
		if f.Name == "gradient" {
			opts.gradientFlag = true
		}
	})
	return opts, nil
}

// validate checks the final settings. A saved gradient is ignored for other sources, a requested one is an error.
func (o *cliOpts) validate() error {
	if err := o.settings.Normalize(); err != nil {
		return err
	}
	if o.gradientFlag && o.settings.Gradient && !o.settings.UseGradient() {
		return fmt.Errorf("-gradient requires -source bg")
	}
	return nil
}

// pushSettings converts the user's settings for a push.
func pushSettings(s config.Settings) push.Settings {
	return push.Settings{
		Address:      s.IP,
		Brightness:   s.Brightness,
		Saturation:   s.EffectiveSaturation(),
		Gradient:     s.UseGradient(),
		GradientLEDs: s.GradientLEDs,
	}
}

// colorSource builds the source the user picked.
func colorSource(s config.Settings) source.Source {
	return source.FromFlag(s.Source, wallpaper.GradientSampleKindFromString(s.GradientSample), s.GradientRow)
}

func main() {
	paths.Init()

	if len(os.Args) >= 2 && os.Args[1] == "tui" {
		if err := runTUI(); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	saved, loadErr := config.Load(paths.ConfigPath)
	opts, err := parseArgs(os.Args[1:], saved, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}

	if opts.showVersion {
		fmt.Println(version)
		os.Exit(0)
	}

	if loadErr != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", loadErr)
		os.Exit(1)
	}

	if opts.settings.IP == "" {
		fmt.Fprintln(os.Stderr,
			"error: WLED IP is required (pass as argument or set ip in ~/.config/omarchy-wled/config.toml)")
		fmt.Fprintln(os.Stderr, "Configure with: omarchy-wled tui")
		os.Exit(1)
	}

	if err := opts.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	syncer := daemon.NewSyncer(colorSource(opts.settings), pushSettings(opts.settings))

	if opts.once {
		if err := syncer.Push(); err != nil {
			os.Exit(1)
		}
		return
	}

	if err := daemon.RunFsnotifyLoop(context.Background(), syncer); err != nil {
		fmt.Fprintf(os.Stderr, "Watch failed: %v — falling back to polling\n", err)
		daemon.RunSentinelPollLoop(syncer)
	}
}
