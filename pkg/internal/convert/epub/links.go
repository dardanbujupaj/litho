package epub

import (
	"net/url"
	"path"
	"strings"
)

// resolve resolves the reference ref of the package file at base and returns
// the package path it names and its fragment, percent-decoded: base itself
// for a fragment alone. external reports one that names no file of the
// package: a URL with a scheme or a host, or one that does not parse.
func resolve(base, ref string) (at, fragment string, external bool) {
	ref = strings.Trim(ref, " \t\n\f\r")
	u, err := url.Parse(ref)
	if err != nil {
		// A bare "%" or a colon in a file name: take the reference as the
		// path it reads as.
		name, frag, _ := strings.Cut(ref, "#")
		if strings.Contains(name, "://") {
			return "", "", true
		}
		return cleanPath(path.Join(path.Dir(base), unescapePath(name))), unescapePath(frag), false
	}
	if u.Scheme != "" || u.Host != "" || u.Opaque != "" {
		return "", "", true
	}
	if u.Path == "" {
		return base, u.Fragment, false
	}
	if strings.HasPrefix(u.Path, "/") {
		return cleanPath(u.Path), u.Fragment, false
	}
	return cleanPath(path.Join(path.Dir(base), u.Path)), u.Fragment, false
}

// unescapePath returns s percent-decoded, s itself when it does not decode.
func unescapePath(s string) string {
	if dec, err := url.PathUnescape(s); err == nil {
		return dec
	}
	return s
}
