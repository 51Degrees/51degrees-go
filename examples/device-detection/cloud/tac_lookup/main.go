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

/**
@example cloud/tac_lookup/main.go
# TAC lookup in the cloud

This example shows how to use the 51Degrees cloud service to list the devices
that match a Type Allocation Code, or TAC. A TAC is the first 8 digits of a
mobile device's IMEI and identifies the device model. More background on TACs
can be found on
[Wikipedia](https://en.wikipedia.org/wiki/Type_Allocation_Code).

One TAC can match several devices, so the Hardware Profile Lookup Cloud
Engine gives a list of device profiles, each with Properties such as
HardwareVendor, HardwareName and HardwareModel. The Pipeline is built in code,
with a Cloud Request Engine that sends the TAC to the cloud service as the
Evidence `query.tac`, followed by the Hardware Profile Lookup Cloud Engine,
which reads the matching profiles from the cloud's response.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/device-detection/cloud/tac_lookup).

## Resource Key

TAC lookup needs a paid subscription, which is described on the
[pricing page](https://51degrees.com/pricing?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=resource-key).
With one, create a Resource Key that includes TAC lookup with HardwareVendor,
HardwareName and HardwareModel on the
[configuration page](https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=resource-key),
then put it in the `_51DEGREES_RESOURCE_KEY` environment variable, or give it
as the example's first argument. Run with no Resource Key, or with one that
does not include TAC lookup, the example says what is missing and where to
get it, and ends without an error.

## Running the example

```
cd examples/device-detection/cloud/tac_lookup
go run .
```
*/

package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/hardwareprofile"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// resourceKeyVariable is the environment variable the example reads the
// Resource Key from.
const resourceKeyVariable = "_51DEGREES_RESOURCE_KEY"

// tacEvidenceKey is the Evidence key a TAC is given under.
const tacEvidenceKey = "query.tac"

// pricingURL is where a paid subscription that includes TAC lookup is
// described.
const pricingURL = "https://51degrees.com/pricing?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=resource-key-required"

// configuratorURL is where a Resource Key is created.
const configuratorURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=resource-key-required"

// noDevices is printed under a TAC that matches no device.
const noDevices = "No devices are associated with this TAC."

// findOutMore is printed when the example finishes.
const findOutMore = `
Find out more
  TAC lookup: https://51degrees.com/documentation/_device_detection__features__tac_lookup.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=find-out-more
  Pricing: https://51degrees.com/pricing?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=find-out-more
  Resource Keys: https://51degrees.com/documentation/_services__cloud__resource_keys.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-cloud-tac_lookup-main.go&utm_term=find-out-more
  https://github.com/51Degrees/51degrees-go
`

// tacs are the TACs the example looks up.
var tacs = []string{"35925406", "86386802"}

func main() {
	resourceKey := os.Getenv(resourceKeyVariable)
	if len(os.Args) > 1 {
		resourceKey = os.Args[1]
	}
	if err := run(resourceKey, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run looks up each TAC in the cloud service with resourceKey and writes the
// devices that match it to out.
func run(resourceKey string, out io.Writer) error {
	if resourceKey == "" {
		// With no Resource Key there is nothing to look up, so the example
		// says how to get one and ends cleanly, which lets it run with no
		// settings.
		fmt.Fprintf(out, "No Resource Key was given, so the example does not "+
			"use the cloud service. TAC lookup needs a paid subscription, "+
			"described at %s. With one, create a Resource Key that includes "+
			"TAC lookup with HardwareVendor, HardwareName and HardwareModel "+
			"at %s, then put it in the %s environment variable or give it as "+
			"the first argument.\n",
			pricingURL, configuratorURL, resourceKeyVariable)
		fmt.Fprint(out, findOutMore)
		return nil
	}

	fmt.Fprintln(out, "This example shows the details of devices associated "+
		"with a given 'Type Allocation Code' or 'TAC'.")
	fmt.Fprintln(out, "More background information on TACs can be found "+
		"through various online sources such as Wikipedia: "+
		"https://en.wikipedia.org/wiki/Type_Allocation_Code")
	fmt.Fprintln(out, "----------------------------------------")

	// The Cloud Request Engine sends the Evidence to the cloud service, and
	// the Hardware Profile Lookup Cloud Engine, which must come after it,
	// reads the matching profiles from the response. The cloud service's
	// address is _51DEGREES_CLOUD_ENDPOINT when that is set.
	requestEngine, err := requestengine.NewBuilder().
		SetResourceKey(resourceKey).
		Build()
	if err != nil {
		return fmt.Errorf("could not create the Cloud Request Engine: %w", err)
	}
	hardwareEngine := hardwareprofile.New(nil)

	// The Pipeline is made once and used for every lookup. Closing it frees
	// what its elements hold. This console example adds no Usage Sharing
	// Element. In normal operation, add one to the Pipeline so that usage
	// is shared.
	pipeline, err := core.NewPipelineBuilder().
		AddFlowElement(requestEngine).
		AddFlowElement(hardwareEngine).
		Build()
	if err != nil {
		return fmt.Errorf("could not build the Pipeline: %w", err)
	}
	defer pipeline.Close()

	if !includesTACLookup(hardwareEngine) {
		fmt.Fprintf(out, "The Resource Key does not include TAC lookup, so no "+
			"devices are listed. TAC lookup needs a paid subscription, "+
			"described at %s. With one, create a Resource Key that includes "+
			"TAC lookup with HardwareVendor, HardwareName and HardwareModel "+
			"at %s.\n", pricingURL, configuratorURL)
		fmt.Fprint(out, findOutMore)
		return nil
	}

	for _, tac := range tacs {
		if err := lookUp(pipeline, tac, out); err != nil {
			return err
		}
	}
	fmt.Fprint(out, findOutMore)
	return nil
}

// includesTACLookup reports whether the Resource Key includes TAC lookup,
// being the Profiles Property of the hardware product. Where the cloud's
// list of Properties could not be read, the lookups go ahead, so that the
// cloud's own error is reported rather than blaming the Resource Key.
func includesTACLookup(engine *hardwareprofile.Engine) bool {
	for _, property := range engine.Properties() {
		if strings.EqualFold(property.Name, hardwareprofile.ProfilesProperty) {
			return true
		}
	}
	return engine.PropertyListRequestFailed()
}

// lookUp writes the devices that match tac to out.
func lookUp(pipeline core.Pipeline, tac string, out io.Writer) error {
	// A Flow Data holds the Evidence for one lookup and its results.
	fd := pipeline.CreateFlowData()
	fd.AddEvidence(tacEvidenceKey, tac)
	if err := fd.Process(); err != nil {
		return fmt.Errorf("could not look up the TAC %s: %w", tac, err)
	}
	data, err := core.Get[*hardwareprofile.Data](fd)
	if err != nil {
		return fmt.Errorf("no hardware profiles for the TAC %s: %w", tac, err)
	}
	profiles, err := data.Profiles().Value()
	if err != nil {
		return fmt.Errorf("no hardware profiles for the TAC %s: %s", tac,
			data.Profiles().NoValueMessage())
	}

	fmt.Fprintf(out, "Which devices are associated with the TAC '%s'?\n", tac)
	if len(profiles) == 0 {
		fmt.Fprintf(out, "\t%s\n", noDevices)
	}
	// Each profile holds the same Properties as a device found by Device
	// Detection, each read by its name in lower case.
	for _, profile := range profiles {
		fmt.Fprintf(out, "\t%s %s (%s)\n",
			valueText(profile, "hardwarevendor"),
			valueText(profile, "hardwarename"),
			valueText(profile, "hardwaremodel"))
	}
	return nil
}

// valueText gives a Property's value as text, or the reason it has none. A
// list gives each of its values.
func valueText(profile *hardwareprofile.DeviceData, name string) string {
	value, err := profile.Get(name)
	if err != nil {
		return err.Error()
	}
	switch v := value.(type) {
	case engines.AspectPropertyValue[[]string]:
		values, err := v.Value()
		if err != nil {
			return v.NoValueMessage()
		}
		return strings.Join(values, ", ")
	case engines.AspectPropertyValue[string]:
		text, err := v.Value()
		if err != nil {
			return v.NoValueMessage()
		}
		return text
	}
	return fmt.Sprint(value)
}
