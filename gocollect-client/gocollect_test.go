// GoCollect daemon, collects data through supplied scripts, writes data
// to a central server.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func assertEqual(t *testing.T, a interface{}, b interface{}, message string) {
	if a != b {
		if len(message) == 0 {
			t.Fatal(fmt.Sprintf("%v != %v", a, b))
		} else {
			t.Fatal(message)
		}
	}
}

func TestConfigBaseIsAbsolute(t *testing.T) {
	dir := t.TempDir()
	absolute := filepath.Join(dir, "gocollect.conf")
	if err := os.WriteFile(absolute, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, absolute)
	if err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{relative, absolute} {
		config := parseConfigOrExit(filename)
		assertEqual(t, config["config_path"][0], dir, "")
	}
}

func TestCreateCollectRunner_Paths(t *testing.T) {
	// The last spool_path wins; all collectors_paths are kept, in order.
	for _, tc := range []struct {
		name       string
		config     configMap
		collectors []string
		spool      string
	}{
		{"defaults", configMap{}, nil, "/var/spool/gocollect"},
		{"absolute", configMap{
			"collectors_path": {"/usr/share/c", "/usr/local/share/c"},
			"spool_path":      {"/var/spool/x"},
		}, []string{"/usr/share/c", "/usr/local/share/c"}, "/var/spool/x"},
		{"relative", configMap{
			"collectors_path": {"/usr/share/c", "collectors", "../c"},
			"spool_path":      {"/var/spool/x", "./spool"},
		}, []string{"/usr/share/c", "/base/etc/collectors", "/base/c"},
			"/base/etc/spool"},
		// An empty spool_path disables spooling. An empty
		// collectors_path must not become the config directory.
		{"empty", configMap{
			"collectors_path": {""},
			"spool_path":      {""},
		}, []string{""}, ""},
	} {
		tc.config["config_path"] = []string{"/base/etc"}
		ret := createCollectRunner(nil, tc.config)
		assertEqual(t, fmt.Sprintf("%q", ret.CollectorsPaths),
			fmt.Sprintf("%q", tc.collectors), tc.name+": collectors_path")
		assertEqual(t, ret.SpoolPath, tc.spool, tc.name+": spool_path")
	}
}

func TestParseArgsOrExit_NoOptions(t *testing.T) {
	os.Args = []string{"prog"}
	args := parseArgsOrExit()
	assertEqual(t, args["one-shot"].Bool, false, "")
	assertEqual(t, args["config"].String, "/etc/gocollect.conf", "")
}

func TestParseArgsOrExit_ShortOpts(t *testing.T) {
	os.Args = []string{"prog", "-s", "-c", "/dev/null"}
	args := parseArgsOrExit()
	assertEqual(t, args["one-shot"].Bool, true, "")
	assertEqual(t, args["config"].String, "/dev/null", "")
}

func TestParseArgsOrExit_VeryShortOpts(t *testing.T) {
	// https://github.com/kesselborn/go-getopt/pull/1
	os.Args = []string{"prog", "-sc", "/foo/bar"}
	args := parseArgsOrExit()
	assertEqual(t, args["one-shot"].Bool, true, "")
	assertEqual(t, args["config"].String, "/foo/bar", "")
}
