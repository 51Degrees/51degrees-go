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
@example cloud/getting_started_web/main.go
# Device Detection in the cloud, in a web application

This example shows how to use the 51Degrees cloud service in a web server to
detect the device, operating system, and browser each request comes from.

The Pipeline is built from the options file `options.json`, which names its
elements in the order they run. The Pipeline's web middleware wraps the
application's handler. For each request, it adds the headers, cookies, and
query to a Flow Data as evidence, processes it, and sets the response headers
the results ask for. The handler then reads the results from the request's
context.

The page also loads a script the middleware serves. The script gathers more
evidence in the browser, such as User-Agent Client Hints, and sends it to the
server, and the page then shows the values that evidence gives.

A Flow Data can't be used by two goroutines at once. The handler copies the
value it needs out of the Flow Data before it starts a goroutine, and gives
the goroutine the copy.

The last element shares usage data with 51Degrees, which helps keep the data
up to date. Take `ShareUsageElement` out of `options.json` to turn it off.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/device-detection/cloud/getting_started_web).

## Resource Key

The cloud service needs a Resource Key that includes Device Detection
properties. Create one for free on the
[configuration page](https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=resource-key),
then put it in the `_51DEGREES_RESOURCE_KEY` environment variable, or give it
as the example's first argument. Run with no Resource Key, the example says
where to create one and which variable to put it in, and ends without an
error.

## Running the example

```
cd examples/device-detection
go run ./cloud/getting_started_web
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
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/dd_cloud"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/javascriptbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/setheaders"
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
const configureURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=resource-key-required"

// contactUs is where to ask about a paid Resource Key, which includes more
// properties.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=paid-resource-key"

// entry is a name and the text shown for it. Key is the name in lower case,
// as the page's script reads a Property.
type entry struct {
	Name, Key, Value string
}

// findOutMore are the links the page and the console end with.
var findOutMore = []entry{
	{Name: "Device Detection", Value: "https://51degrees.com/device-detection?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=find-out-more"},
	{Name: "Resource Keys", Value: "https://51degrees.com/documentation/_services__cloud__resource_keys.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=find-out-more"},
	{Name: "Property Dictionary", Value: "https://51degrees.com/developers/property-dictionary?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-getting_started_web-main.go&utm_term=find-out-more"},
	{Name: "Source code", Value: "https://github.com/51Degrees/51degrees-go"},
}

// properties are the Properties the page shows. A Property the Resource Key
// does not include is reported as missing.
var properties = []string{
	"IsMobile",
	"DeviceType",
	"HardwareVendor",
	"HardwareName",
	"PlatformName",
	"PlatformVersion",
	"BrowserName",
	"BrowserVersion",
}

// freeProperties are the Properties a free Resource Key includes. The rest
// are in a paid Resource Key.
var freeProperties = map[string]bool{
	"IsMobile":   true,
	"DeviceType": true,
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
			"use the cloud service. Create one that includes Device Detection "+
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
	handler := web.NewMiddleware(pipeline).Handler(http.HandlerFunc(servePage))

	listener, err := net.Listen("tcp", "localhost:"+listenPort())
	if err != nil {
		return err
	}
	// The system chooses the port in use when listenPort gives 0.
	port := listener.Addr().(*net.TCPAddr).Port
	fmt.Fprintf(out, "Server listening on port: %d\n", port)
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return server.Serve(listener)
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
	registry.Register("DeviceDetectionCloudEngine", dd_cloud.Factory)
	registry.Register("SetHeadersElement", setheaders.Factory)
	registry.Register("JsonBuilderElement", jsonbuilder.Factory)
	registry.Register("JavaScriptBuilderElement", javascriptbuilder.Factory)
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
	data, err := core.Get[*dd_cloud.Data](fd)
	if err != nil {
		log.Printf("no Device Detection results: %v", err)
		http.Error(w, "The device could not be detected.", http.StatusInternalServerError)
		return
	}

	model := struct {
		Properties, Evidence, ResponseHeaders, FindOutMore []entry
		NeedsPaid                                          bool
		Configure, ContactUs, Script                       string
	}{
		Evidence:        evidenceUsed(fd),
		ResponseHeaders: headersSet(w.Header()),
		FindOutMore:     findOutMore,
		Configure:       configureURL,
		ContactUs:       contactUs,
		Script:          web.DefaultJavaScriptURL,
	}
	for _, name := range properties {
		key := strings.ToLower(name)
		text, included := valueText(data, key)
		if !included && !freeProperties[name] {
			model.NeedsPaid = true
		}
		model.Properties = append(model.Properties, entry{name, key, text})
	}

	// A Flow Data can't be used by two goroutines at once, so the value is
	// copied out here and the goroutine is given the copy. It must not be
	// given fd or data.
	deviceType, _ := valueText(data, "devicetype")
	go logVisit(r.URL.Path, deviceType)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pageTemplate.Execute(w, model); err != nil {
		log.Printf("could not write the page: %v", err)
	}
}

// logVisit stands for work done after the response, such as writing to a
// database.
func logVisit(path, deviceType string) {
	log.Printf("%q was visited with the device type %q", path, deviceType)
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

// headersSet gives the headers in header, in the order of their names.
func headersSet(header http.Header) []entry {
	var set []entry
	for name, values := range header {
		set = append(set, entry{Name: name, Value: strings.Join(values, ", ")})
	}
	sort.Slice(set, func(i, j int) bool { return set[i].Name < set[j].Name })
	return set
}

// valueText gives a Property's value as text, or the reason it has none, and
// whether the Property is in the results. A list gives each of its values.
func valueText(data *dd_cloud.Data, name string) (string, bool) {
	value, err := data.Get(name)
	if err != nil {
		return "This property is not in the results, so the Resource Key may not include it.", false
	}
	switch v := value.(type) {
	case engines.AspectPropertyValue[[]string]:
		values, err := v.Value()
		if err != nil {
			return v.NoValueMessage(), true
		}
		return strings.Join(values, ", "), true
	case engines.AspectPropertyValue[string]:
		text, err := v.Value()
		if err != nil {
			return v.NoValueMessage(), true
		}
		return text, true
	}
	return fmt.Sprint(value), true
}
