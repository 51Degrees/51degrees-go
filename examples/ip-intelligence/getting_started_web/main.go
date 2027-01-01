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
@example getting_started_web/main.go
# IP Intelligence on-premise, in a web application

This example shows how to use the on-premise engine in a web server to find out
about the IP address each request comes from, such as the network it is
registered to and the country it is registered in.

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

It runs with the free Lite data file, and shows the properties that only the
Enterprise data file has as needing it.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/ip-intelligence/getting_started_web).

@include{doc} example-require-datafile-ipi.txt

## Running the example

```
cd examples/ip-intelligence
go run ./getting_started_web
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
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/51Degrees/51degrees-go/examples/ip-intelligence/common"
	"github.com/51Degrees/51degrees-go/ip-intelligence/v4/ipi_onpremise"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/usagesharing"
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

// dataFilePlaceholder stands in the options file for the path of the data file,
// which the example puts in its place.
const dataFilePlaceholder = "!!YOUR_DATA_FILE!!"

// contactUs is where to ask for a copy of the Enterprise data file, which has
// the properties the free data files leave out.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web-main.go&utm_term=enterprise-data-file"

// entry is a name and the text shown for it.
type entry struct {
	Name, Value string
}

// findOutMore are the links the page ends with.
var findOutMore = []entry{
	{Name: "IP Intelligence", Value: "https://51degrees.com/ip-intelligence?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web-main.go&utm_term=find-out-more"},
	{Name: "Property Dictionary", Value: "https://51degrees.com/developers/property-dictionary?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-getting_started_web-main.go&utm_term=find-out-more"},
	{Name: "Source code", Value: "https://github.com/51Degrees/51degrees-go"},
}

// properties are the Properties the page shows. The free Lite data file has the
// first three, and the Enterprise data file has them all.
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

func main() {
	// RunExample gives the free Lite file, found or downloaded, unless the
	// _51DEGREES_IPI_PATH environment variable names another.
	common.RunExample(func(params *common.ExampleParams) error {
		// The Pipeline is made once and used for every request.
		pipeline, err := buildPipeline(params.DataFile)
		if err != nil {
			return fmt.Errorf("could not build the Pipeline: %w", err)
		}
		defer pipeline.Close()

		// The page says which Properties need the Enterprise data file when
		// the data file is a free one.
		engine := pipeline.GetElement(ipi_onpremise.DataKey).(*ipi_onpremise.PipelineEngine)
		free := common.IsFreeDataFile(engine.Engine(), properties)

		// The middleware runs the Pipeline for each request before the
		// handler. It reads the X-Forwarded-For header only from the proxies
		// named here, being those on this computer. Name your own in their
		// place.
		middleware := web.NewMiddleware(pipeline,
			web.WithTrustedProxies("127.0.0.0/8", "::1/128"))
		handler := middleware.Handler(servePage(free))

		listener, port, err := common.Listen()
		if err != nil {
			return err
		}
		fmt.Printf("Server listening on port: %d\n", port)
		return http.Serve(listener, handler)
	})
}

// buildPipeline builds the Pipeline from the options file, with dataFile in
// place of the placeholder.
func buildPipeline(dataFile string) (core.Pipeline, error) {
	var opts core.PipelineOptions
	if err := json.Unmarshal(options, &opts); err != nil {
		return nil, err
	}
	for _, element := range opts.Elements {
		if element.BuildParameters["DataFile"] == dataFilePlaceholder {
			element.BuildParameters["DataFile"] = dataFile
		}
	}

	// Each element the options name is built by the factory registered under
	// its BuilderName.
	registry := core.NewBuilderRegistry()
	registry.Register("SequenceElement", sequence.Factory)
	registry.Register(ipi_onpremise.BuilderName, ipi_onpremise.Factory)
	registry.Register("ShareUsageElement", usagesharing.Factory)
	return registry.BuildFromConfiguration(opts, nil)
}

// servePage gives a handler that answers a request with the results of its Flow
// Data. free says that the data file is a free one.
func servePage(free bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// The middleware keeps the request's Flow Data in the request's
		// context.
		fd, ok := web.FromContext(r.Context())
		if !ok {
			http.Error(w, "The request has no Flow Data.", http.StatusInternalServerError)
			return
		}
		data, err := core.Get[*ipi_onpremise.Data](fd)
		if err != nil {
			log.Printf("no IP Intelligence results: %v", err)
			http.Error(w, "The IP address could not be looked up.", http.StatusInternalServerError)
			return
		}

		model := struct {
			Address                           string
			Properties, Evidence, FindOutMore []entry
			NeedsEnterprise                   bool
			ContactUs                         string
		}{
			Address:         address(fd),
			Evidence:        evidenceUsed(fd),
			FindOutMore:     findOutMore,
			NeedsEnterprise: free,
			ContactUs:       contactUs,
		}
		for _, name := range properties {
			text := common.NeedsEnterprise
			if !free || common.FreeProperties[name] {
				text = valueText(data, name)
			}
			model.Properties = append(model.Properties, entry{name, text})
		}

		// A Flow Data can't be used by two goroutines at once, so the value
		// is copied out here and the goroutine is given the copy. It must not
		// be given fd or data.
		country := valueText(data, "RegisteredCountry")
		go logVisit(r.URL.Path, country)

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := pageTemplate.Execute(w, model); err != nil {
			log.Printf("could not write the page: %v", err)
		}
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

// evidenceUsed gives the evidence in fd that the engine uses, in the order of
// its names.
func evidenceUsed(fd core.FlowData) []entry {
	engine := fd.Pipeline().GetElement(ipi_onpremise.DataKey)
	var used []entry
	for key, value := range fd.Evidence().AsMap() {
		if engine.EvidenceKeyFilter().Include(key) {
			used = append(used, entry{Name: key, Value: fmt.Sprint(value)})
		}
	}
	sort.Slice(used, func(i, j int) bool { return used[i].Name < used[j].Name })
	return used
}

// valueText gives each of a Property's values as text with its weighting, or
// the reason it has none.
func valueText(data *ipi_onpremise.Data, name string) string {
	property, err := data.WeightedValues(name)
	if err != nil {
		return err.Error()
	}
	values, err := property.Value()
	if err != nil {
		return property.NoValueMessage()
	}
	parts := make([]string, 0, len(values))
	for _, w := range values {
		parts = append(parts, fmt.Sprintf("%v (%.2f)", w.Value(), w.Weighting()))
	}
	return strings.Join(parts, ", ")
}
