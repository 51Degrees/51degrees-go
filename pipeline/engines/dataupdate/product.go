/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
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

package dataupdate

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// ProductReader is implemented by an Engine that can name the product of its
// data file as the 51Degrees Distributor names it, such as V4TAC. When the
// license keys hold several products and the data update URL names none, the
// check asks for the product this gives. Without it, or when the product is
// not one of those offered, such a check fails with StatusHTTPSError and an
// error that names the products offered.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/data-updates.md#license-keys-with-several-products
type ProductReader interface {
	// DataFileProduct returns the product name of the data file the Engine
	// has loaded. Before the Engine has loaded one, it is that of the data
	// file at path, which is Config.DataFilePath, read from its header. It is
	// an empty string when the product is not known.
	DataFileProduct(path string) string
}

// redirectLimit is the most redirects that one check for an update follows.
const redirectLimit = 20

// checkClient returns the HTTP client for one check for an update. It is a
// copy of the client of the service with the redirect rule of a check. A
// redirect it does not follow is returned as the response. A client that has
// its own CheckRedirect is used as it is.
func (s *Service) checkClient() *http.Client {
	if s.httpClient.CheckRedirect != nil {
		return s.httpClient
	}
	client := *s.httpClient
	followed := 0
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		from := via[len(via)-1].URL
		if followed >= redirectLimit || (from.Scheme == "https" && req.URL.Scheme == "http") {
			return http.ErrUseLastResponse
		}
		followed++
		return nil
	}
	return &client
}

// productParameter is the query parameter of a Distributor URL that names the
// product.
const productParameter = "Product"

// productSeparator is written between the products offered in a message.
const productSeparator = ","

// productNameCharacters is the longest product name taken from a response.
const productNameCharacters = 64

// productsOfferedCount is the most products taken from a response.
const productsOfferedCount = 32

// productChoiceBytes is the most that is read of a 300 (Multiple Choices)
// response.
const productChoiceBytes = 1 << 20

// availableUrisName names the list in the body of a 300 (Multiple Choices)
// response that holds one URI for each product. It is matched by exact case.
const availableUrisName = "AvailableUris"

// productsOffered reads the products a 300 (Multiple Choices) response offers,
// being the Product parameter of each URI in its AvailableUris list, in the
// order of the response. An entry that gives no product name is left out. The
// result is empty when the body gives no product.
func productsOffered(resp *http.Response) []string {
	body, err := io.ReadAll(io.LimitReader(resp.Body, productChoiceBytes))
	if err != nil {
		return nil
	}
	// A map keeps the exact case of each name.
	var fields map[string]json.RawMessage
	var entries []json.RawMessage
	if json.Unmarshal(body, &fields) != nil ||
		json.Unmarshal(fields[availableUrisName], &entries) != nil {
		return nil
	}
	var offered []string
	for _, entry := range entries {
		var uri string
		if json.Unmarshal(entry, &uri) != nil {
			continue
		}
		parsed, err := url.Parse(uri)
		if err != nil {
			continue
		}
		if name := productOf(parsed); isProductName(name) {
			offered = append(offered, name)
			if len(offered) == productsOfferedCount {
				break
			}
		}
	}
	return offered
}

// isProductName reports whether name is one to productNameCharacters letters,
// digits, '_', '-' and '.', which is all a product name holds.
func isProductName(name string) bool {
	if name == "" || len(name) > productNameCharacters {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '_', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

// chooseProduct returns the product offered that is the product of the data
// file, whatever its case, as the response wrote it. It returns an error that
// names the products offered when there is none. shown is the URL that
// offered them, with its license keys masked.
func (r *registration) chooseProduct(offered []string, shown string, keys []string) (string, error) {
	product := ""
	if reader, ok := r.engine.(ProductReader); ok {
		product = reader.DataFileProduct(r.cfg.DataFilePath)
	}
	for _, name := range offered {
		if strings.EqualFold(name, product) {
			return name, nil
		}
	}
	return "", &CheckError{fmt.Sprintf("Product '%s' is not offered by data update service at '%s' "+
		"for engine '%s'. Products offered: '%s'", product, shown, r.engineName,
		core.MaskLicenseKeysIn(strings.Join(offered, productSeparator), keys)), nil}
}

// urlWithProduct returns rawURL with product added to the end of its query as
// its one Product parameter. The other parameters are kept as they are
// written, in their order.
func urlWithProduct(rawURL, product string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	var kept []string
	for _, pair := range queryPairs(parsed.RawQuery) {
		if !isProductPair(pair) {
			kept = append(kept, pair)
		}
	}
	parsed.RawQuery = strings.Join(
		append(kept, productParameter+"="+url.QueryEscape(product)), "&")
	return parsed.String(), nil
}

// queryPairs splits a query as it is written into its pairs, and gives none
// for an empty query.
func queryPairs(rawQuery string) []string {
	if rawQuery == "" {
		return nil
	}
	return strings.Split(rawQuery, "&")
}

// isProductPair reports whether a pair of a query as it is written is a
// Product parameter, whatever the case or escaping of its name.
func isProductPair(pair string) bool {
	name, _, _ := strings.Cut(pair, "=")
	return strings.EqualFold(unescape(name), productParameter)
}

// productOf returns the value of the first Product parameter of u, or an
// empty string when it has none.
func productOf(u *url.URL) string {
	for _, pair := range queryPairs(u.RawQuery) {
		if isProductPair(pair) {
			_, value, _ := strings.Cut(pair, "=")
			return unescape(value)
		}
	}
	return ""
}

// namesProduct reports whether rawURL has a Product parameter with a value,
// whatever the case or escaping of its name. A request to such a URL asks for
// a configured product.
func namesProduct(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	for _, pair := range queryPairs(parsed.RawQuery) {
		if _, value, _ := strings.Cut(pair, "="); value != "" && isProductPair(pair) {
			return true
		}
	}
	return false
}

// answeredBy returns the address that gave resp, which is target unless the
// client followed a redirect.
func answeredBy(resp *http.Response, target string) string {
	if resp.Request == nil || resp.Request.Response == nil || resp.Request.URL == nil {
		return target
	}
	return resp.Request.URL.String()
}
