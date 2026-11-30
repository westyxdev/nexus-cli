package selfupdate

import "strings"

// DefaultOrigin is the public distribution host for CLI releases.
const DefaultOrigin = "https://get.westyx.dev/cli"

// manifestFile is the manifest filename appended to every distribution URL.
const manifestFile = "/manifest.json"

// ManifestURL returns the manifest URL and a version prefix constraint.
//
// version can be:
//   - "" (channel-only)
//   - "vX.Y.Z" (exact - fetches the immutable per-version manifest)
//   - "vX.Y" (major.minor - fetches the channel manifest; prefix "X.Y." is returned
//     and the caller must verify the fetched version matches)
//
// channel is "stable", "beta", or "dev".
func ManifestURL(origin, version, channel string) (url string, prefix string) {
	v := strings.TrimPrefix(version, "v")
	switch {
	case v == "":
		return channelURL(origin, channel), ""
	case strings.Count(v, ".") == 2:
		return origin + "/" + v + manifestFile, ""
	default:
		return channelURL(origin, channel), v + "."
	}
}

func channelURL(origin, channel string) string {
	if channel == "" || channel == "stable" {
		return origin + manifestFile
	}
	return origin + "/channels/" + channel + manifestFile
}
