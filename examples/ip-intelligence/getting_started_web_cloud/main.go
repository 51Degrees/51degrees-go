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

/**
@example getting_started_web_cloud/main.go
# IP Intelligence in the cloud, in a web application

This example shows how to use the 51Degrees cloud service in a web server to
find out about the IP address each request comes from, such as the network it
is registered to and the country it is in.

The Pipeline is built from the options file `options.json`, which names its
elements in the order they run. The Pipeline's web middleware wraps the
application's handler. For each request, it adds the IP address, the headers,
and the query to a Flow Data as evidence, and processes it. The handler then
reads the results from the request's context.

The page has a form to look up another address. The form sends it in the
`client-ip` query field, which the middleware adds as the `query.client-ip`
evidence. That evidence is used before the address the connection came from.

A server behind a proxy or load balancer sees the proxy's address. Name the
addresses of your proxies with `web.WithTrustedProxies`, and the middleware
reads the visitor's address from the `X-Forwarded-For` header those proxies
send. This example trusts a proxy on the same computer.

A Flow Data can't be used by two goroutines at once. The handler copies the
value it needs out of the Flow Data before it starts a goroutine, and gives
the goroutine the copy.

The last element shares usage data with 51Degrees, which helps keep the data
up to date. Take `ShareUsageElement` out of `options.json` to turn it off.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/ip-intelligence/getting_started_web_cloud).

## Resource Key

The cloud service needs a Resource Key that includes IP Intelligence
properties. Create one for free on the
[configuration page](https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=resource-key),
then put it in the `_51DEGREES_RESOURCE_KEY` environment variable, or give it
as the example's first argument. Run with no Resource Key, the example says
where to create one and which variable to put it in, and ends without an
error.

## Running the example

```
cd examples/ip-intelligence
go run ./getting_started_web_cloud
```

Then open http://localhost:5151 in a browser. To listen on another port, put it
in the `_51DEGREES_EXAMPLE_HTTP_PORTS` environment variable.
*/

package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/51Degrees/51degrees-go/ip-intelligence/v4/ipi_cloud"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/usagesharing"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
	"github.com/51Degrees/51degrees-go/pipeline/v4/web"
)

// options is the options file the Pipeline is built from.
//
//go:embed options.json
var options []byte

// page is the template of the page the example serves.
//
//go:embed page.html
var page string

var pageTemplate = template.Must(template.New("page").Parse(page))

// resourceKeyPlaceholder stands in the options file for the Resource Key,
// which the example puts in its place.
const resourceKeyPlaceholder = "!!YOUR_RESOURCE_KEY!!"

// resourceKeyVariable is the environment variable the example reads the
// Resource Key from.
const resourceKeyVariable = "_51DEGREES_RESOURCE_KEY"

// configureURL is where a Resource Key can be created for free.
const configureURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=resource-key-required"

// contactUs is where to ask about a paid Resource Key, which includes more
// properties.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=paid-resource-key"

// entry is a name and the text shown for it.
type entry struct {
	Name, Value string
}

// findOutMore are the links the page and the console end with.
var findOutMore = []entry{
	{Name: "IP Intelligence", Value: "https://51degrees.com/ip-intelligence?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=find-out-more"},
	{Name: "Resource Keys", Value: "https://51degrees.com/documentation/_services__cloud__resource_keys.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=find-out-more"},
	{Name: "Property Dictionary", Value: "https://51degrees.com/developers/property-dictionary?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web_cloud-main.go&utm_term=find-out-more"},
	{Name: "Source code", Value: "https://github.com/51Degrees/51degrees-go"},
}

// properties are the Properties the page shows. A Property the Resource Key
// does not include is reported as missing.
var properties = []string{
	"RegisteredName",
	"RegisteredOwner",
	"RegisteredCountry",
	"IpRangeStart",
	"IpRangeEnd",
	"Country",
	"CountryCode",
	"CountryCode3",
	"Region",
	"State",
	"Town",
	"Latitude",
	"Longitude",
	"Areas",
	"AccuracyRadiusMin",
	"TimeZoneOffset",
}

// freeProperties are the Properties a free Resource Key includes. The rest need
// a paid Resource Key, and several of them are only in the Pro and Bespoke
// Resource Keys.
var freeProperties = map[string]bool{
	"Country": true,
}

func main() {
	resourceKey := os.Getenv(resourceKeyVariable)
	if len(os.Args) > 1 {
		resourceKey = os.Args[1]
	}
	if err := run(resourceKey, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run serves the page until the program ends, and says on out which port it
// listens on. With no Resource Key it says how to get one and returns.
func run(resourceKey string, out io.Writer) error {
	if resourceKey == "" {
		fmt.Fprintf(out, "No Resource Key was given, so the example does not "+
			"use the cloud service. Create one that includes IP Intelligence "+
			"properties for free at %s, then put it in the %s environment "+
			"variable or give it as the first argument.\n\nFind out more\n",
			configureURL, resourceKeyVariable)
		for _, link := range findOutMore {
			fmt.Fprintf(out, "  %s: %s\n", link.Name, link.Value)
		}
		return nil
	}

	// The Pipeline is made once and used for every request.
	pipeline, err := buildPipeline(resourceKey)
	if err != nil {
		return fmt.Errorf("could not build the Pipeline: %w", err)
	}
	defer pipeline.Close()

	// The middleware runs the Pipeline for each request before the handler.
	// It reads the X-Forwarded-For header only from the proxies named here,
	// being those on this computer. Name your own in their place.
	middleware := web.NewMiddleware(pipeline,
		web.WithTrustedProxies("127.0.0.0/8", "::1/128"))
	handler := middleware.Handler(http.HandlerFunc(servePage))

	listener, err := net.Listen("tcp", "localhost:"+listenPort())
	if err != nil {
		return err
	}
	// The system chooses the port in use when listenPort gives 0.
	port := listener.Addr().(*net.TCPAddr).Port
	fmt.Fprintf(out, "Server listening on port: %d\n", port)
	return http.Serve(listener, handler)
}

// buildPipeline builds the Pipeline from the options file, with resourceKey in
// place of the placeholder.
func buildPipeline(resourceKey string) (core.Pipeline, error) {
	var opts core.PipelineOptions
	if err := json.Unmarshal(options, &opts); err != nil {
		return nil, err
	}
	for _, element := range opts.Elements {
		if element.BuildParameters["ResourceKey"] == resourceKeyPlaceholder {
			element.BuildParameters["ResourceKey"] = resourceKey
		}
	}

	// Each element the options name is built by the factory registered under
	// its BuilderName.
	registry := core.NewBuilderRegistry()
	registry.Register("SequenceElement", sequence.Factory)
	registry.Register("CloudRequestEngine", requestengine.Factory)
	registry.Register("IpiCloudEngine", ipi_cloud.Factory)
	registry.Register("ShareUsageElement", usagesharing.Factory)
	return registry.BuildFromConfiguration(opts, nil)
}

// listenPort gives the port to listen on, being the first one the
// _51DEGREES_EXAMPLE_HTTP_PORTS environment variable lists, or 5151.
func listenPort() string {
	ports := os.Getenv("_51DEGREES_EXAMPLE_HTTP_PORTS")
	if port := strings.TrimSpace(strings.Split(ports, ",")[0]); port != "" {
		return port
	}
	return "5151"
}

// servePage answers a request with the results of its Flow Data.
func servePage(w http.ResponseWriter, r *http.Request) {
	// The middleware keeps the request's Flow Data in the request's context.
	fd, ok := web.FromContext(r.Context())
	if !ok {
		http.Error(w, "The request has no Flow Data.", http.StatusInternalServerError)
		return
	}
	data, err := core.Get[*ipi_cloud.Data](fd)
	if err != nil {
		log.Printf("no IP Intelligence results: %v", err)
		http.Error(w, "The IP address could not be looked up.", http.StatusInternalServerError)
		return
	}

	model := struct {
		Address                           string
		Properties, Evidence, FindOutMore []entry
		NeedsPaid                         bool
		Configure, ContactUs              string
	}{
		Address:     address(fd),
		Evidence:    evidenceUsed(fd),
		FindOutMore: findOutMore,
		Configure:   configureURL,
		ContactUs:   contactUs,
	}
	for _, name := range properties {
		text, included := valueText(data, strings.ToLower(name))
		if !included && !freeProperties[name] {
			model.NeedsPaid = true
		}
		model.Properties = append(model.Properties, entry{name, text})
	}

	// A Flow Data can't be used by two goroutines at once, so the value is
	// copied out here and the goroutine is given the copy. It must not be
	// given fd or data.
	country, _ := valueText(data, "country")
	go logVisit(r.URL.Path, country)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pageTemplate.Execute(w, model); err != nil {
		log.Printf("could not write the page: %v", err)
	}
}

// logVisit stands for work done after the response, such as writing to a
// database.
func logVisit(path, country string) {
	log.Printf("%q was visited with the country %q", path, country)
}

// address gives the IP address the results are for, being the one in the query
// or else the one the request came from.
func address(fd core.FlowData) string {
	for _, key := range []string{"query.client-ip", "server.client-ip"} {
		if value, ok := fd.Evidence().Get(key); ok && value != "" {
			return fmt.Sprint(value)
		}
	}
	return ""
}

// evidenceUsed gives the evidence in fd that the cloud service uses, in the
// order of its names.
func evidenceUsed(fd core.FlowData) []entry {
	engine := fd.Pipeline().GetElement(requestengine.DataKey)
	var used []entry
	for key, value := range fd.Evidence().AsMap() {
		if engine.EvidenceKeyFilter().Include(key) {
			used = append(used, entry{Name: key, Value: fmt.Sprint(value)})
		}
	}
	sort.Slice(used, func(i, j int) bool { return used[i].Name < used[j].Name })
	return used
}

// valueText gives a Property's value as text, or the reason it has none, and
// whether the Property is in the results. A weighted Property gives each
// value with its weighting.
func valueText(data *ipi_cloud.Data, name string) (string, bool) {
	value, err := data.Get(name)
	if err != nil {
		return "This property is not in the results, so the Resource Key may not include it.", false
	}
	switch v := value.(type) {
	case engines.AspectPropertyValue[[]core.WeightedValue[string]]:
		values, err := v.Value()
		if err != nil {
			return v.NoValueMessage(), true
		}
		parts := make([]string, 0, len(values))
		for _, w := range values {
			parts = append(parts, fmt.Sprintf("%s (%.2f)", w.Value(), w.Weighting()))
		}
		return strings.Join(parts, ", "), true
	case engines.AspectPropertyValue[string]:
		text, err := v.Value()
		if err != nil {
			return v.NoValueMessage(), true
		}
		return text, true
	}
	return fmt.Sprint(value), true
}
