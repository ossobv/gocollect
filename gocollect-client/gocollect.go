// GoCollect daemon, collects data through supplied scripts, writes data
// to a central server.
package main

import (
	"bytes"
	"fmt"
	getopt "github.com/ossobv/go-getopt"
	"io/ioutil"
	golog "log"
	"log/syslog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ossobv/gocollect/gocollect-client/log"
	"github.com/ossobv/gocollect/gocollect-client/runner"
	"github.com/ossobv/gocollect/gocollect-client/runnerinst"
	"github.com/ossobv/gocollect/gocollect-client/sanejoin"
	"github.com/ossobv/gocollect/gocollect-client/signal"

	// Import builtin collectors.
	_ "github.com/ossobv/gocollect/gocollect-client/collectors"
)

// Initialized by -X ldflag. (Should be const, but is not allowed by the
// language.)
var versionStr string

// The configfile consists of a series of key=value pairs where key is
// not unique. However, for keys where only a single value makes sense,
// only the *last* value found will be used.
type configMap map[string]([]string)

const defaultConfigFile = "/etc/gocollect.conf"
const defaultRegidFilename = "/var/lib/gocollect/core.id.regid"

func printVersionAndExit() {
	fmt.Printf(
		("gocollect (GoCollect sysinfo collector) %s\n" +
			"Copyright (C) 2016-2025 OSSO B.V.\n" +
			"License GPLv3+: GNU GPL version 3 or later " +
			"<http://gnu.org/licenses/gpl.html>.\n" +
			"This is free software: you are free to change " +
			"and redistribute it.\n" +
			"There is NO WARRANTY, to the extent permitted by law.\n" +
			"\n" +
			"Written by Walter Doekes. " +
			"See <https://github.com/ossobv/gocollect>.\n"),
		versionStr)
	os.Exit(0)
}

func printErrorAndExit(errstr string, optionDefinition getopt.Options) {
	fmt.Fprintf(
		os.Stderr, "%s: %s\n\n%s\nSee --help for more info.\n",
		filepath.Base(os.Args[0]), errstr,
		strings.TrimSpace(optionDefinition.Usage()))
	os.Exit(1)
}

func getOptionDefinition() getopt.Options {
	return getopt.Options{
		// ..4...8......16......24......32......40......48......56......64
		Description: ("GoCollect collects data through a series of scripts " +
			"and publishes it to\na central server."),
		Definitions: getopt.Definitions{
			{OptionDefinition: "config|c",
				Description:  "config file",
				Flags:        (getopt.Optional | getopt.ExampleIsDefault),
				DefaultValue: defaultConfigFile},
			{OptionDefinition: "one-shot|s",
				Description: "run once and exit " +
					"(implied when using --test-key)",
				Flags:        getopt.Flag,
				DefaultValue: false},
			{OptionDefinition: "test-key|k",
				Description:  "print single collector output on stdout",
				Flags:        getopt.Optional,
				DefaultValue: ""},
			{OptionDefinition: "without-root",
				Description:  "allow run as non-privileged user",
				Flags:        getopt.Flag,
				DefaultValue: false},
			{OptionDefinition: "version|V",
				Description:  "print version",
				Flags:        getopt.Flag,
				DefaultValue: false},
		},
	}
}

func parseArgsOrExit() (options map[string]getopt.OptionValue) {
	optionDefinition := getOptionDefinition()
	options, arguments, passThrough, e := optionDefinition.ParseCommandLine()

	// Check and print help before checking option syntax.
	if _, ok := options["help"]; ok {
		fmt.Print(optionDefinition.Help())
		os.Exit(0)
	} else if e != nil {
		printErrorAndExit(e.Error(), optionDefinition)
	} else if len(arguments) > 0 {
		printErrorAndExit("too many arguments", optionDefinition)
	} else if val, ok := options["version"]; ok && val.Bool {
		printVersionAndExit()
	} else if len(passThrough) != 0 {
		errstr := fmt.Sprintf("excess args after -- %#v", passThrough)
		printErrorAndExit(errstr, optionDefinition)
	}

	// debugPrintOptions(options)
	return options
}

func debugPrintOptions(options map[string]getopt.OptionValue) {
	for key, value := range options {
		fmt.Printf("%s = %v\n", key, value)
	}
}

func parseConfigOrExit(filename string) (config configMap) {
	data, e := ioutil.ReadFile(filename)
	if e != nil {
		fmt.Fprintf(
			os.Stderr, "%s: %s\n\nSee --help for more info.\n",
			filepath.Base(os.Args[0]), e.Error())
		os.Exit(1)
	}

	// Resolve the base before main changes the working directory to /tmp.
	base, e := filepath.Abs(filepath.Dir(filename))
	if e != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", filepath.Base(os.Args[0]), e)
		os.Exit(1)
	}
	config = configMap{}
	config["config_path"] = []string{base}
	parseConfigWithIncludes(&config, filename, data, 0)
	// debugPrintConfig(config)
	return config
}

func parseConfigWithIncludes(config *configMap, filename string,
	data []byte, depth int) {
	if depth >= 10 {
		fmt.Fprintf(
			os.Stderr, "%s: Ridiculous include depth in %s config file!\n",
			filepath.Base(os.Args[0]), filename)
		os.Exit(1)
	}

	for i, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] != '#' {
			args := bytes.SplitN(line, []byte{'='}, 2)
			if len(args) == 2 {
				key := string(bytes.TrimSpace(args[0]))
				value := string(bytes.TrimSpace(args[1]))

				if key == "include" {
					newData, e := ioutil.ReadFile(value)
					if e == nil {
						parseConfigWithIncludes(config, value, newData,
							depth+1)
					}
				} else {
					(*config)[key] = append((*config)[key], value)
				}

			} else {
				fmt.Fprintf(
					os.Stderr, "%s:%d: missing equals sign\n", filename, i)
			}
		}
	}
}

func debugPrintConfig(config configMap) {
	for key := range config {
		for _, val := range config[key] {
			fmt.Printf("%s = %s\n", key, val)
		}
	}
}

func checkOptionsOrExit(options map[string]getopt.OptionValue) {
	// Check that user is root.
	if os.Getuid() != 0 && !options["without-root"].Bool {
		if _, ok := options["test-key"]; ok {
			fmt.Fprintf(
				os.Stderr,
				("%s: Beware, running the collector as non-superuser may " +
					"yield incomplete data.\n"),
				filepath.Base(os.Args[0]))
			// don't exit
		} else {
			fmt.Fprintf(
				os.Stderr,
				("%s: Running gocollect as non-privileged user may " +
					"cause several\n" +
					"collectors to return too little info. Pass " +
					"--without-root to bypass this check.\n"),
				filepath.Base(os.Args[0]))
			os.Exit(1)
		}
	}

	// Using --test-key implies --one-shot.
	if _, ok := options["test-key"]; ok && !options["one-shot"].Bool {
		options["one-shot"] = getopt.OptionValue{Bool: true}
	}
}

// resolveConfigPath makes a path from the config absolute, relative to
// the directory of the (main) config file. The empty string is kept
// as is: an empty spool_path means "disabled".
func resolveConfigPath(base string, path string) string {
	if path == "" {
		return ""
	}
	return sanejoin.Join(base, path)
}

func createCollectRunner(
	options map[string]getopt.OptionValue, config configMap) (
	ret runner.Runner) {

	// Take options and config and extract relevant values.
	if keys, ok := config["api_key"]; ok {
		ret.APIKey = keys[len(keys)-1] // must have len>=1
	}
	if urls, ok := config["register_url"]; ok {
		ret.RegisterURL = urls[len(urls)-1] // must have len>=1
	}
	if urls, ok := config["push_url"]; ok {
		ret.PushURL = urls[len(urls)-1] // must have len>=1
	}
	ret.ConfigPathBase = config["config_path"][0]
	for _, path := range config["collectors_path"] {
		ret.CollectorsPaths = append(
			ret.CollectorsPaths, resolveConfigPath(ret.ConfigPathBase, path))
	}
	ret.RegidFilename = defaultRegidFilename
	ret.GoCollectVersion = versionStr

	// Spool / sampled collector settings.
	ret.SpoolPath = "/var/spool/gocollect"
	if vals, ok := config["spool_path"]; ok {
		ret.SpoolPath = resolveConfigPath(
			ret.ConfigPathBase, vals[len(vals)-1])
	}
	ret.SampledN = 10
	if vals, ok := config["sampled_n"]; ok {
		if n, err := strconv.Atoi(vals[len(vals)-1]); err == nil && n > 0 {
			ret.SampledN = n
		}
	}
	ret.SampledPrefixes = []string{"app."}
	if vals, ok := config["sampled_prefixes"]; ok {
		ret.SampledPrefixes = strings.Fields(vals[len(vals)-1])
	}

	return ret
}

func setupLogger(oneShot bool) *golog.Logger {
	// Drop stdin. We may need stdout/stderr though.
	os.Stdin.Close()

	// Initialize logger, based on oneshot boolean.
	var logger *golog.Logger
	if oneShot {
		logger = golog.New(os.Stderr, "", golog.LstdFlags)
	} else {
		tmp, err := syslog.NewLogger(syslog.LOG_DAEMON|syslog.LOG_INFO, 0)
		if err == nil {
			logger = tmp
		} else {
			fmt.Fprintf(os.Stderr, "error opening syslog: %s\n", err)
			logger = golog.New(os.Stderr, "", golog.LstdFlags)
		}
	}
	return logger
}

// minInt() is min() for golang pre-1.21.
func minInt(a int, b int) int {
	if a < b {
		return a
	}
	return b
}

func main() {
	// Check basic arguments.
	options := parseArgsOrExit()
	oneShot := options["one-shot"].Bool
	// Check config file.
	config := parseConfigOrExit(options["config"].String)
	// Passed options scan.
	checkOptionsOrExit(options)
	// Extract arguments, creating a runner.Runner.
	collectRunner := createCollectRunner(options, config)
	runnerinst.SetRunner(&collectRunner)
	defer runnerinst.SetRunner(nil)
	// Create and set global logger.
	log.Log = setupLogger(oneShot)

	// Do the work in /tmp. In case sub applications want to write cache
	// files or similar.
	os.Chdir("/tmp")

	// Single test key.
	if testKey, ok := options["test-key"]; ok {
		result := collectRunner.Get(testKey.String)
		if result == "" {
			os.Exit(1)
		}
		fmt.Print(result)
		return
	}

	// We're done with stdout.
	os.Stdout.Close()

	// One-shot: run everything once (using spool data when available
	// for sampled collectors) and exit.
	if oneShot {
		if !collectRunner.Push() {
			log.Log.Fatal("collectRunner.Push() returned false")
		}
		return
	}

	// Set up vars and start daemon loop.
	const fullInterval = 4 * 3600 // 4 hours
	samplesPerPush := collectRunner.SampledN
	if samplesPerPush < 1 {
		samplesPerPush = 1
	}

	// Sampled collectors (app.*) are sampled every sampleInterval and
	// their output is written to the spool directory. At push time
	// (every SampledN samples = fullInterval) Push() reads the mode
	// (most frequent value) from the spool instead of running them live.
	// = every sampleInterval
	//
	// Non-sampled collectors run live at Push() time.
	// = once every fullInterval
	var sampleInterval int = fullInterval / samplesPerPush

	daemonLoop(collectRunner, sampleInterval, samplesPerPush)
}

// daemonLoop runs forever.
func daemonLoop(collectRunner runner.Runner,
	sampleInterval int, samplesPerPush int) {
	// Use signals to sleep in the main thread.
	sigHandler := signal.NewAlarmHupUsr1()

	interval := sampleInterval
	// We want to run immediately after startup (e.g. after boot).
	sampleCount := samplesPerPush

	for {
		// Sample every iteration, those that need sampling. For
		// unsampled ones, this is a no-op.
		collectRunner.Sample()

		// If we have enough samples, we're running for approximately
		// fullInterval. (Assuming every collector takes negligible time.)
		if sampleCount >= samplesPerPush {
			// Push() runs all non-sampled collectors live and takes the
			// mode from the sampled collectors.
			ret := collectRunner.Push()
			if ret {
				// All is well.
				sampleCount = 0
				interval = sampleInterval
			} else {
				// retryAttempt: how many pushes have failed so far.
				retryAttempt := sampleCount - samplesPerPush
				// While retry interval is lower than the sampleInterval,
				// we're sampling _faster than usual_.
				// But that should not be a problem unless the lowest
				// interval is really low.
				// Exponential backoff: 300, 600, 1200, ... capped at sampleInterval.
				// Clamp retryAttempt against integer overflow.
				interval = 300 * (1 << minInt(retryAttempt, 10)) // max 300k = 3.5 days
				if interval > sampleInterval {
					interval = sampleInterval
				}
				log.Log.Printf(
					"push failed, count %d, retry +%d",
					sampleCount, interval)
			}
		}

		signal.Alarm(interval)
		sig := <-sigHandler.Chan // wait for SIGALRM or SIGHUP or SIGUSR1
		if sig.String() == "alarm clock" {
			// SIGALARM, add one to the count.
			sampleCount++
		} else {
			// SIGHUP/SIGUSR1, force immediate push.
			sampleCount = samplesPerPush
			signal.Alarm(0)
			log.Log.Printf("Got %s to wake up early", sig.String())
		}
	}
}
