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

package common

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
)

// LiteDataFile is the free data file the examples use when
// _51DEGREES_IPI_PATH names no other. The data repository links it, so an
// example downloads it the first time it runs.
const LiteDataFile = "51Degrees-LiteV41.ipi"

// AsnDataFile is the free data file the performance, reload and update
// examples use, which is far smaller than the Lite file. The data repository
// links it too.
const AsnDataFile = "51Degrees-IPIV4AsnIpiV41.ipi"

// EvidenceFile holds the addresses the offline processing, performance and
// reload examples read when _51DEGREES_EVIDENCE_YAML names no other file.
// The data repository has it.
const EvidenceFile = "evidence.yml"

// ListenPort returns the port a web example listens on, being the first one
// the _51DEGREES_EXAMPLE_HTTP_PORTS environment variable lists, or 5151.
func ListenPort() string {
	ports := os.Getenv("_51DEGREES_EXAMPLE_HTTP_PORTS")
	if port := strings.TrimSpace(strings.Split(ports, ",")[0]); port != "" {
		return port
	}
	return "5151"
}

// Listen listens on ListenPort, and returns the listener with the port in
// use, which the system chooses when ListenPort is 0.
func Listen() (net.Listener, int, error) {
	listener, err := net.Listen("tcp", "localhost:"+ListenPort())
	if err != nil {
		return nil, 0, err
	}
	return listener, listener.Addr().(*net.TCPAddr).Port, nil
}

type ExampleParams struct {
	LicenseKey     string
	DataFile       string
	IterationCount int
	EvidenceYaml   string
}

type ExampleFunc func(params *ExampleParams) error

// RunExample runs the example with the data file _51DEGREES_IPI_PATH names,
// or the free Lite data file.
func RunExample(exampleFunc ExampleFunc) {
	_, file, _, _ := runtime.Caller(1)
	runExample(LiteDataFile, exampleFunc, file)
}

// RunExampleWithDataFile runs the example with the data file
// _51DEGREES_IPI_PATH names, or the free data file given.
func RunExampleWithDataFile(free string, exampleFunc ExampleFunc) {
	_, file, _, _ := runtime.Caller(1)
	runExample(free, exampleFunc, file)
}

// runExample runs the example whose source file is file, then prints where
// to find out more.
func runExample(free string, exampleFunc ExampleFunc, file string) {
	licenseKey := os.Getenv("_51DEGREES_LICENSE_KEY")

	dataFile := os.Getenv("_51DEGREES_IPI_PATH")
	if dataFile == "" {
		dataFile = free
	}

	evidenceYaml := os.Getenv("_51DEGREES_EVIDENCE_YAML")
	if evidenceYaml == "" {
		evidenceYaml = GetDataFolderFile(EvidenceFile)
	}

	params := &ExampleParams{
		LicenseKey:   licenseKey,
		DataFile:     GetDataFile(dataFile),
		EvidenceYaml: evidenceYaml,
	}

	err := exampleFunc(params)
	if err != nil {
		panic(err)
	}

	// Every example ends with where to find out more, tagged with its file.
	fmt.Print(FindOutMore(ExampleContent(file)))
}
