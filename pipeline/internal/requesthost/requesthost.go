/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2026 51 Degrees Mobile Experts Limited, Davidson House,
 * Forbury Square, Reading, Berkshire, United Kingdom RG1 3EU.
 *
 * This Original Work is licensed under the European Union Public Licence
 * (EUPL) v.1.2 and is subject to its terms as set out below.
 *
 * If a copy of the EUPL was not distributed with this file, You can obtain
 * one at https://opensource.org/licenses/EUPL-1.2.
 *
 * The 'Compatible Licences' set out in the Appendix to the EUPL (as may be
 * amended by the European Commission) shall be deemed incompatible for
 * the purposes of the Work and the provisions of the compatibility
 * clause in Article 5 of the EUPL shall not apply.
 *
 * If using the Work as, or as part of, a network application, by
 * including the attribution notice(s) required under Article 5 of the EUPL
 * in the end user terms of the application under an appropriate heading,
 * such notice(s) shall fulfill the requirements of that article.
 * ********************************************************************* */

// Package requesthost gives the host that a request names.
package requesthost

import (
	"net/http"
	"net/url"
	"strings"
)

// Of returns the host of r, with any port. It is empty where the request line
// has an http or https URL that names no host, as RFC 9110 section 4.2.1
// requires a URL to name one. A CONNECT request has a host and a port there, and
// no URL.
func Of(r *http.Request) string {
	if r.Method != http.MethodConnect && targetNamesNoHost(r.RequestURI) {
		return ""
	}
	return r.Host
}

// targetNamesNoHost reports whether target, the request target as it was sent,
// is an http or https URL with no host. The URL of a request does not tell, as
// a middleware can set its scheme.
func targetNamesNoHost(target string) bool {
	if target == "" || strings.HasPrefix(target, "/") {
		return false
	}
	u, err := url.ParseRequestURI(target)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == ""
}
