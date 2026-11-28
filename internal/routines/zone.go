package routines

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

func localTime(t *time.Time, zone *time.Location) *time.Time {
	if t == nil {
		return nil
	}
	local := t.In(zone)
	return &local
}

func displayZone(name string) string {
	if strings.HasPrefix(name, "Local (") {
		return "Server local time"
	}
	return name
}

// A running service sees changes to the system zone file without a restart.
// TZ, when supplied at launch, selects the process zone instead.
func systemZone() func() (*time.Location, string) {
	if tz, ok := os.LookupEnv("TZ"); ok {
		tz = strings.TrimPrefix(tz, ":")
		if tz == "" {
			tz = "UTC"
		}
		return func() (*time.Location, string) { return time.Local, tz }
	}
	zone, name := time.Local, time.Local.String()
	var previous os.FileInfo
	return func() (*time.Location, string) {
		const path = "/etc/localtime"
		info, err := os.Stat(path)
		if err != nil || (previous != nil && os.SameFile(info, previous) && info.ModTime() == previous.ModTime()) {
			return zone, name
		}
		target, _ := filepath.EvalSymlinks(path)
		_, label, ok := strings.Cut(target, "/zoneinfo/")
		if !ok {
			label = "Local"
		}
		data, err := os.ReadFile(path)
		if err == nil {
			if loc, err := time.LoadLocationFromTZData(label, data); err == nil {
				zone, name, previous = loc, label, info
				if label == "Local" {
					name = label + " (" + info.ModTime().UTC().Format(time.RFC3339) + ")"
				}
			}
		}
		return zone, name
	}
}
