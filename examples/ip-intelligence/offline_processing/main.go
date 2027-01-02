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
@example offline_processing/main.go
# Offline processing example of using 51Degrees IP intelligence.

This example demonstrates one possible use of the 51Degrees on-premise IP intelligence
API and data for offline data processing. It also demonstrates that you can reuse the
retrieved results for multiple uses and only then release it.

It first compares the performance profiles, by looking up the same addresses with
each.

This example is available in full on [GitHub](https://github.com/51Degrees/51degrees-go/tree/main/examples/ip-intelligence/offline_processing).

@include{doc} example-require-datafile-ipi.txt

## In detail, the example shows how to

### 1. Specify config for engine:

This setting specifies the performance profile that will be used when initializing the C library.
<br/>
```
config := ipi_interop.NewConfigIpi(ipi_interop.InMemory)
```
<br/>
### 2. Initialization of the engine with the following parameters:

```
engine, err := ipi_onpremise.New(

	// Optimized config provided
	ipi_onpremise.WithConfigIpi(config),
	// Path to your data file
	ipi_onpremise.WithDataFile(params.DataFile),
	// Enable automatic updates.
	ipi_onpremise.WithAutoUpdate(false),
	// Optional properties configuration
	ipi_onpremise.WithProperties(common.Properties),

)
```
<br/>
<b>WithConfigIpi</b> allows to configure the Ipi matching algorithm.
<br/>
```
ipi_onpremise.WithConfigIpi(config)
```
<br/>
<b>WithDataFile</b> sets the path to the local data file, this parameter is required to start the engine
<br/>
```
ipi_onpremise.WithDataFile(params.DataFile),
```
<br/>
<b>WithAutoUpdate</b> enables or disables auto update
<br/>
```
ipi_onpremise.WithAutoUpdate(false),
```
<br/>
<b>WithProperties</b> (Optional) Configures the list of properties to be returned. If not configured - all properties will be returned.

```
ipi_onpremise.WithProperties(common.Properties),
```
<br/>
### 3. Run evidence processing with parameters

```
runOfflineProcessing(engine, params)
```
<br/>
### 4. Load evidence one by one from the EvidenceYaml file

```
file, err := os.OpenFile(evidenceFilePath, os.O_RDONLY, 0444)
if err != nil {
	log.Fatalf("Failed to open file \"%s\".\n", evidenceFilePath)
}
defer func() {
	if err := file.Close(); err != nil {
		log.Fatalf("Failed to close file \"%s\".\n", evidenceFilePath)
	}
}()
```
<br/>
### 5. Create a new file for writing processed evidence

```
outFile, err := os.Create(outputFilePath)
if err != nil {
	log.Fatalf("Failed to create file %s.\n", outputFilePath)
}
defer func() {
	if err := outFile.Close(); err != nil {
		log.Fatalf("Failed to close file \"%s\".\n", outputFilePath)
	}
}()
```
<br/>
### 6. Get values by property

```
// For most properties (non-weighted):
value, found := result.GetValueByProperty(property)

// For MCC property (weighted):
value, weight, found := result.GetValueWeightByProperty(property)
```
<br/>
### 7. Compare the performance profiles

InMemory loads the whole data file into memory. LowMemory reads what each
lookup needs from the file. HighPerformance and Balanced keep part of the data
file in memory. The data file is read once before the comparison, and each
profile looks up every address once before it is timed.
The times depend on your computer, your disk, and your data file, so run the
comparison with your own before you choose.

```
compareProfiles(params)
```
*/

package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/51Degrees/51degrees-go/examples/ip-intelligence/common"
	"github.com/51Degrees/51degrees-go/ip-intelligence/v4/ipi_interop"
	"github.com/51Degrees/51degrees-go/ip-intelligence/v4/ipi_onpremise"
	"github.com/goccy/go-yaml"
)

// contactUs is where to ask for a copy of the Enterprise data file, which has
// the properties the free data files leave out.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=examples-ip-intelligence-offline_processing-main.go&utm_term=enterprise-data-file"

// PropertiesData represents a structured data type containing various property fields commonly associated with network or location data.
type PropertiesData struct {
	IpRangeStart      any `yaml:"ip-range-start"`
	IpRangeEnd        any `yaml:"ip-range-end"`
	AccuracyRadiusMin any `yaml:"accuracy-radius-min"`
	AccuracyRadiusMax any `yaml:"accuracy-radius-max"`
	RegisteredCountry any `yaml:"registered-country"`
	RegisteredName    any `yaml:"registered-name"`
	Longitude         any `yaml:"longitude"`
	Latitude          any `yaml:"latitude"`
	Areas             any `yaml:"areas"`
	Mcc               any `yaml:"mcc"`
}

// getIpi retrieves property data and associated comments for the specified IP address using the provided engine.
// Returns structured property data, a map of YAML comments, and an error if one occurs.
func getIpi(engine *ipi_onpremise.Engine, IpAddress string) (*PropertiesData, yaml.CommentMap, error) {
	result, err := engine.Process(IpAddress)
	if err != nil {
		log.Printf("Error processing Getting Started Example: %v", err)
		return nil, nil, err
	}

	data := &PropertiesData{}

	comments := yaml.CommentMap{}

	for _, property := range common.Properties {
		var value any
		var weight float64
		var found bool

		// Only Mcc property has weight
		if property == "Mcc" {
			value, weight, found = result.GetValueWeightByProperty(property)
		} else {
			value, found = result.GetValueByProperty(property)
		}

		if !found {
			continue
		}

		switch property {
		case "IpRangeStart":
			data.IpRangeStart = value
			// No weight comment for non-weighted properties
		case "IpRangeEnd":
			data.IpRangeEnd = value
			// No weight comment for non-weighted properties
		case "AccuracyRadiusMin":
			data.AccuracyRadiusMin = value
			// No weight comment for non-weighted properties
		case "AccuracyRadiusMax":
			data.AccuracyRadiusMax = value
			// No weight comment for non-weighted properties
		case "RegisteredCountry":
			data.RegisteredCountry = value
			// No weight comment for non-weighted properties
		case "RegisteredName":
			data.RegisteredName = value
			// No weight comment for non-weighted properties
		case "Longitude":
			data.Longitude = value
			// No weight comment for non-weighted properties
		case "Latitude":
			data.Latitude = value
			// No weight comment for non-weighted properties
		case "Areas":
			data.Areas = value
			// No weight comment for non-weighted properties
		case "Mcc":
			data.Mcc = value
			// Only Mcc has weight comment
			comments["$.mcc"] = []*yaml.Comment{
				yaml.LineComment(fmt.Sprintf("Weight: %.1f", weight)),
			}
		}
	}

	return data, comments, nil
}

// runOfflineProcessing processes an evidence YAML file, retrieves IP-related data, and writes the output to a new YAML file.
func runOfflineProcessing(engine *ipi_onpremise.Engine, params *common.ExampleParams) {
	evidenceFilePath := common.GetFilePathByPath(params.EvidenceYaml)
	evDir := filepath.Dir(evidenceFilePath)
	evBase := strings.TrimSuffix(filepath.Base(evidenceFilePath), filepath.Ext(evidenceFilePath))
	outputFilePath := fmt.Sprintf("%s/%s.processed.yml", evDir, evBase)

	outFile, err := os.Create(outputFilePath)
	if err != nil {
		log.Fatalf("Failed to create file %s.\n", outputFilePath)
	}
	defer func() {
		if err := outFile.Close(); err != nil {
			log.Fatalf("Failed to close file \"%s\".\n", outputFilePath)
		}
	}()

	// Open the Evidence Records file for processing
	file, err := os.OpenFile(evidenceFilePath, os.O_RDONLY, 0444)
	if err != nil {
		log.Fatalf("Failed to open file \"%s\".\n", evidenceFilePath)
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Fatalf("Failed to close file \"%s\".\n", evidenceFilePath)
		}
	}()

	// Create a new scanner to read the file line by line
	scanner := bufio.NewScanner(file)

	// Loop through the file and read each line
	for scanner.Scan() {
		line := scanner.Text() // Get the line as a string

		var doc map[string]string
		if err := yaml.Unmarshal([]byte(line), &doc); err != nil {
			log.Printf("Failed to unmarshal line \"%s\".\n", line)
			continue
		}

		// if the line is empty - skip this line
		if doc == nil {
			continue
		}

		if _, err = outFile.WriteString("---\n"); err != nil {
			log.Printf("Failed to write end for file \"%s\". %v\n", outputFilePath, err)
			continue
		}

		// process client-ip from the file
		data, comments, err := getIpi(engine, doc["server.client-ip"])
		if err != nil {
			log.Printf("Failed to get Ipi for line \"%s\".\n", line)
			continue
		}

		// marshal data to yaml
		dataYml, err := yaml.MarshalWithOptions(data, yaml.WithComment(comments))
		if err != nil {
			log.Printf("Failed to marshal Ipi for line \"%s\".\n", line)
			continue
		}

		if _, err = outFile.Write(dataYml); err != nil {
			log.Printf("Failed to write to file \"%s\".\n", outputFilePath)
			continue
		}
	}

	if _, err = outFile.WriteString("...\n"); err != nil {
		log.Printf("Failed to write end for file \"%s\". %v\n", outputFilePath, err)
	}

	// Check for errors during the scan
	if err := scanner.Err(); err != nil {
		log.Fatalf("Error reading file: %s", err)
	}
}

// profiles are the performance profiles compared.
var profiles = []struct {
	name    string
	profile ipi_interop.PerformanceProfile
}{
	{"InMemory", ipi_interop.InMemory},
	{"HighPerformance", ipi_interop.HighPerformance},
	{"Balanced", ipi_interop.Balanced},
	{"LowMemory", ipi_interop.LowMemory},
}

// comparedAddresses is how many addresses are looked up with each profile.
const comparedAddresses = 1000

// compareProfiles looks up the same addresses with each performance profile,
// one at a time, and prints how long each took. The data file is read first, so
// that it is likely to be in the system's cache for every profile.
func compareProfiles(params *common.ExampleParams) {
	addresses := readAddresses(common.GetFilePathByPath(params.EvidenceYaml), comparedAddresses)
	if len(addresses) == 0 {
		return
	}
	readOnce(params.DataFile)
	fmt.Printf("Comparison of performance profiles, with %d addresses:\n", len(addresses))
	for _, p := range profiles {
		start := time.Now()
		engine, err := ipi_onpremise.New(
			ipi_onpremise.WithConfigIpi(ipi_interop.NewConfigIpi(p.profile)),
			ipi_onpremise.WithDataFile(params.DataFile),
			ipi_onpremise.WithAutoUpdate(false),
			ipi_onpremise.WithTempDataCopy(false),
			ipi_onpremise.WithProperties(common.Properties),
		)
		if err != nil {
			log.Fatalf("Failed to create engine with %s: %v", p.name, err)
		}
		loaded := time.Since(start)

		// The first round fills the engine's caches and counts the results.
		found, failed := 0, 0
		for _, address := range addresses {
			values, err := engine.Process(address)
			if err != nil {
				failed++
				continue
			}
			if _, ok := values.GetValueByProperty("RegisteredCountry"); ok {
				found++
			}
		}

		// The second round times Process, which also copies the values out.
		start = time.Now()
		for _, address := range addresses {
			engine.Process(address)
		}
		each := time.Since(start) / time.Duration(len(addresses))
		// The engine is stopped before the next is made, so that only one
		// holds the data file at a time.
		engine.Stop()

		fmt.Printf("\t%s: loaded in %d ms, %.1f microseconds for each address, "+
			"%d with a RegisteredCountry, %d failed\n", p.name, loaded.Milliseconds(),
			float64(each.Nanoseconds())/1000, found, failed)
	}
	fmt.Println()
}

// readOnce reads the file at path to its end.
func readOnce(path string) {
	file, err := os.Open(path)
	if err != nil {
		log.Fatalf("Failed to open file \"%s\".\n", path)
	}
	defer file.Close()
	if _, err := io.Copy(io.Discard, file); err != nil {
		log.Fatalf("Error reading file: %s", err)
	}
}

// readAddresses gives the first count addresses in the evidence file.
func readAddresses(path string, count int) []string {
	file, err := os.Open(path)
	if err != nil {
		log.Fatalf("Failed to open file \"%s\".\n", path)
	}
	defer file.Close()

	var addresses []string
	scanner := bufio.NewScanner(file)
	for len(addresses) < count && scanner.Scan() {
		var doc map[string]string
		if err := yaml.Unmarshal(scanner.Bytes(), &doc); err != nil {
			continue
		}
		if address := doc["server.client-ip"]; address != "" {
			addresses = append(addresses, address)
		}
	}
	if err := scanner.Err(); err != nil {
		log.Fatalf("Error reading file: %s", err)
	}
	return addresses
}

// main is the entry point of the application. It initializes configuration, engine, and executes offline processing.
func main() {
	common.RunExample(
		func(params *common.ExampleParams) error {
			compareProfiles(params)

			//Create config
			config := ipi_interop.NewConfigIpi(ipi_interop.InMemory)

			//Create on-premise engine
			engine, err := ipi_onpremise.New(
				// Optimized config provided
				ipi_onpremise.WithConfigIpi(config),
				// Path to your data file
				ipi_onpremise.WithDataFile(params.DataFile),
				// Enable automatic updates.
				ipi_onpremise.WithAutoUpdate(false),
				ipi_onpremise.WithTempDataCopy(false),
				// Defined list of properties
				ipi_onpremise.WithProperties(common.Properties),
			)
			if err != nil {
				log.Fatalf("Failed to create engine: %v", err)
			}
			// Stopping the engine frees its data set. Deferring the call
			// stops it however this function returns.
			defer engine.Stop()

			// Run example
			runOfflineProcessing(engine, params)

			if common.IsFreeDataFile(engine, common.Properties) {
				common.PrintNeedsEnterprise(common.Properties, contactUs)
			}

			return nil
		})
}
