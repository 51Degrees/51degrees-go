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
@example onpremise/update_polling_interval/update_polling_interval.go
This example shows how to set the interval at which the onpremise Engine
polls for a new data file.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/device-detection/onpremise/update_polling_interval).

@include{doc} example-require-licensekey.txt
@include{doc} example-require-datafile.txt

When the License Key holds several products, the engine asks for the
product of the data file it has loaded, such as V4TAC for TAC-HashV41.hash.
To ask for another product, give its name with -product. The example
downloads from the 51Degrees Distributor. To download from another address
that answers as the Distributor does, such as a copy you host, give it with
-url.

```
go run ./onpremise/update_polling_interval -product V4TAC -url https://example.com/api/v2/download
```
*/

package main

import (
	"flag"
	"fmt"
	"log"
	"net/url"
	"time"

	"github.com/51Degrees/51degrees-go/device-detection/v4/onpremise"
	dd_example "github.com/51Degrees/51degrees-go/examples/device-detection/dd"
	"github.com/51Degrees/51degrees-go/examples/device-detection/onpremise/common"
)

// contactUs is where to ask for a licence key and a copy of the Enterprise
// data file, which automatic updates download.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-onpremise-update_polling_interval-update_polling_interval.go&utm_term=licence-key"

// enterpriseCopy is where to ask for a copy of the Enterprise data file, when
// the data file in use lacks a property the example shows.
const enterpriseCopy = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-device-detection-onpremise-update_polling_interval-update_polling_interval.go&utm_term=enterprise-data-file"

var (
	product = flag.String("product", "",
		"the product to download, such as V4TAC, in place of the product "+
			"of the data file")
	dataUpdateUrl = flag.String("url", "",
		"the address to download updates from, in place of the "+
			"Distributor's")
)

// updateUrl gives the address with what the Distributor reads from the
// query added to it, being the License Key, the type of data file and
// Download=True. A value the address has already is kept.
func updateUrl(address, licenseKey string) (string, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	for _, parameter := range [][2]string{
		{"LicenseKeys", licenseKey},
		{"Type", "HashV41"},
		{"Download", "True"},
	} {
		if query.Get(parameter[0]) == "" {
			query.Set(parameter[0], parameter[1])
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// properties are those the example shows. The free data file has the
// platform and browser ones, and the Enterprise data file has them all.
var properties = []string{
	"HardwareVendor",
	"HardwareName",
	"HardwareModel",
	"PlatformName",
	"PlatformVersion",
	"BrowserName",
	"DeviceType",
}

// processExampleEvidence shows the properties for the evidence, and returns
// whether any needs the Enterprise data file.
func processExampleEvidence(engine *onpremise.Engine, evidence []onpremise.Evidence) bool {
	//Process evidence. There are no results to free when it fails.
	resultsHash, err := engine.Process(evidence)
	if err != nil {
		log.Printf("Failed to process evidence: %v", err)
		return false
	}
	defer resultsHash.Free()
	missing := false
	//Get values from results
	for _, property := range properties {
		if !dd_example.HasProperty(resultsHash, property) {
			log.Printf("%s: %s", property, dd_example.NeedsEnterprise)
			missing = true
			continue
		}
		value, _ := resultsHash.ValuesString(property, ",")
		log.Printf("%s: %s", property, value)
	}
	log.Printf("\n")
	return missing
}

// runWithoutUpdates shows the data file the example has, once, when there is
// no licence key to download updates with.
func runWithoutUpdates(params common.ExampleParams) {
	engine, err := onpremise.New(
		onpremise.WithDataFile(params.DataFile),
		onpremise.WithAutoUpdate(false),
	)
	if err != nil {
		log.Fatalf("Failed to create engine: %v", err)
	}
	defer engine.Stop()

	processExampleEvidence(engine, common.ExampleEvidenceDesktop)
	processExampleEvidence(engine, common.ExampleEvidenceMobile)

	fmt.Printf("Automatic updates download a new data file with a "+
		"License Key, which _51DEGREES_LICENSE_KEY gives. Contact us for a "+
		"key and a copy at %s\n", contactUs)
}

func main() {
	flag.Parse()
	common.RunExample(
		func(params common.ExampleParams) error {
			if params.LicenseKey == "" {
				runWithoutUpdates(params)
				return nil
			}

			// For automatic updates to work you will need to provide a license key.
			// A license key comes with a paid data file, from https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-onpremise-update_polling_interval-update_polling_interval.go&utm_term=main
			updates := onpremise.WithLicenseKey(params.LicenseKey)
			if *dataUpdateUrl != "" {
				// Download from the address -url gives in place of the
				// Distributor's. The license key is only added to the
				// Distributor's address, so it goes in this one's query.
				address, err := updateUrl(*dataUpdateUrl, params.LicenseKey)
				if err != nil {
					return err
				}
				updates = onpremise.WithDataUpdateUrl(address)
			}

			//Create on-premise engine
			engine, err := onpremise.New(
				// Path to your data file
				onpremise.WithDataFile(params.DataFile),

				// The license key, which the engine adds to the
				// Distributor's address, or the address -url gives.
				updates,

				// Ask for the product -product names, as the Distributor
				// spells it, such as V4TAC. When none is given, no product
				// is named. The first request then names no product, and
				// when the License Key holds several products the engine
				// asks for the product of the data file it has loaded.
				onpremise.WithProduct(*product),

				// Enable automatic updates.
				onpremise.WithAutoUpdate(true),

				// Set the frequency in seconds that the pipeline should
				// check for updates to data files. The example checks every
				// few seconds so that an update can arrive while it waits
				// between its two sets of lookups. A recommended polling
				// interval in a production environment is around 30
				// minutes, which is 1800 seconds.
				onpremise.WithPollingInterval(3),

				// Set the maximum random time in seconds added to each polling
				// interval. A new time from 0 up to this maximum is drawn for
				// each interval, so that multiple instances in a datacenter do
				// not poll for updates at the same time. A recommended amount
				// in production environments is 600 seconds.
				onpremise.WithRandomization(1),

				// Enable update on startup, the auto update system
				// will be used to check for an update before the
				// device detection engine is created.
				onpremise.WithUpdateOnStart(false),

				// By default a temp copy should be created, unless you are using InMemory performance profile
				// onpremise.WithTempDataCopy(false),

				// File System Watcher is by default enabled
				// onpremise.WithFileWatch(false),

				// By default logging is on
				// onpremise.WithLogging(false),

				// Custom logger implementing LogWriter interface can be passed
				// onpremise.WithCustomLogger()

				// Name the properties to show, so that each is looked for in
				// the new data file too. The default is all the properties of
				// the first data file.
				onpremise.WithProperties(properties),
			)

			if err != nil {
				log.Fatalf("Failed to create engine: %v", err)
			}

			defer engine.Stop()

			//process before file has been updated
			processExampleEvidence(engine, common.ExampleEvidenceDesktop)
			processExampleEvidence(engine, common.ExampleEvidenceMobile)

			<-time.After(20 * time.Second)

			//process again after the file has presumably been updated
			missing := processExampleEvidence(engine, common.ExampleEvidenceDesktop)
			missing = processExampleEvidence(engine, common.ExampleEvidenceMobile) || missing
			if missing {
				fmt.Print(dd_example.EnterpriseNote(enterpriseCopy))
			}

			return nil
		},
	)
}
