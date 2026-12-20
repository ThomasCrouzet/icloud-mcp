package onboard

import (
	"os"
	"strings"
	"time"
)

// zoneinfoMarker separates the zoneinfo folder from the zone name in the
// target of /etc/localtime, on Linux and on macOS.
const zoneinfoMarker = "zoneinfo/"

// ZoneSources are the inputs of the system time zone detection. Tests inject
// them, so a result never depends on the zone of the test host.
type ZoneSources struct {
	// TZ is the value of the TZ environment variable.
	TZ string
	// Localtime returns the target of the /etc/localtime link.
	Localtime func() (string, error)
	// LocalName is the name of the local zone of the process.
	LocalName string
}

// SystemZoneSources returns the sources of this host. Only the interactive
// setup reads them. The server never calls it.
func SystemZoneSources() ZoneSources {
	return ZoneSources{
		TZ:        os.Getenv("TZ"),
		Localtime: func() (string, error) { return os.Readlink("/etc/localtime") },
		LocalName: time.Local.String(),
	}
}

// DetectZone returns the IANA zone name of the first source that names one:
// TZ, then the target of /etc/localtime, then the local zone name. It returns
// an empty string when no source names a valid zone.
func DetectZone(sources ZoneSources) string {
	tz := strings.TrimPrefix(strings.TrimSpace(sources.TZ), ":")
	if name := zoneFromPath(tz); validZone(name) {
		return name
	}
	if validZone(tz) {
		return tz
	}
	if sources.Localtime != nil {
		if target, err := sources.Localtime(); err == nil {
			if name := zoneFromPath(target); validZone(name) {
				return name
			}
		}
	}
	if name := strings.TrimSpace(sources.LocalName); validZone(name) {
		return name
	}
	return ""
}

// zoneFromPath returns the zone name after the zoneinfo folder of a path, or
// an empty string.
func zoneFromPath(path string) string {
	index := strings.LastIndex(path, zoneinfoMarker)
	if index < 0 {
		return ""
	}
	return path[index+len(zoneinfoMarker):]
}

// validZone reports whether name is an IANA zone name that the server loader
// accepts for ICLOUD_MCP_DEFAULT_TZ. "Local" names no zone.
func validZone(name string) bool {
	if name == "" || name == "Local" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}
