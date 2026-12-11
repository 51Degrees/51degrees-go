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

package dd

// #include <string.h>
// #include "device-detection-cxx.h"
// #include "device-detection-cxx.h"
// #include "device-detection-cxx.h"
import "C"
import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"strings"
	"unsafe"
)

// Match method
type MatchMethod int

// Types of method
const (
	None MatchMethod = iota
	Performance
	Combined
	Predictive
)

var cMethodMap = map[C.HashMatchMethod]MatchMethod{
	C.FIFTYONE_DEGREES_HASH_MATCH_METHOD_NONE:        None,
	C.FIFTYONE_DEGREES_HASH_MATCH_METHOD_PERFORMANCE: Performance,
	C.FIFTYONE_DEGREES_HASH_MATCH_METHOD_COMBINED:    Combined,
	C.FIFTYONE_DEGREES_HASH_MATCH_METHOD_PREDICTIVE:  Predictive,
}

// ResultsHash wraps around a pointer to a value of C ResultsHash structure.
//
// A ResultsHash is not safe to use from several goroutines at once, because
// reading a value writes into the native results, and ResultsHash takes no
// lock. The caller is responsible for thread-safe access, so a caller that
// shares one between goroutines coordinates that itself, for example with a
// sync.Mutex of its own.
type ResultsHash struct {
	CPtr     *C.ResultsHash
	CResults *interface{} // Pointer to a slice holding C results
	// indexes are those of the manager the results were created from.
	indexes propertyIndexes
}

/* Constructor and Destructor */

// resultsFinalizer check if C resource has been explicitly
// freed by Free method. Panic if it was not.
func resultsFinalizer(res *ResultsHash) {
	if res.CPtr != nil {
		panic("ERROR: ResultsHash should be freed explicitly by " +
			"its Free method.")
	}
}

// NewResultsHash create a new ResultsHash object. This matches the C API
// fiftyoneDegreesResultsHashCreate. uaCapacity maps to the deprecated
// userAgentCapacity, which upstream no longer uses. We call the underlying
// function directly rather than the ResultsHashCreate synonym because upstream
// turned the synonym into a two-argument function-like macro, which cgo cannot
// expand. Passing 0 mirrors what that macro injects; uaCapacity is ignored but
// kept to keep the public signature stable for callers.
//
// A ResultsHash is not safe to use from several goroutines at once, so one
// belongs to one goroutine at a time. The caller is responsible for
// thread-safe access to one it shares.
func NewResultsHash(
	manager *ResourceManager,
	uaCapacity uint32,
	overridesCapacity uint32) *ResultsHash {
	r := C.fiftyoneDegreesResultsHashCreate(
		manager.CPtr,
		0,
		C.uint32_t(overridesCapacity))

	// Map the items list to Go slice. This is done once so every access to
	// each result won't have to cast and create the slice again.
	//
	// The size of C.ResultHash array is governed by the address space and
	// and max value of a Integer. Thus take max Integer value and divided by
	// the size of a single C.ResultHash to make sure the total size of the array
	// will not be bigger than the size of the address space and the max Integer
	// value.
	var cResults interface{} = (*[math.MaxInt32 / int(C.sizeof_ResultHash)]C.ResultHash)(
		unsafe.Pointer(r.items))[:r.capacity:r.capacity]
	res := &ResultsHash{CPtr: r, CResults: &cResults, indexes: manager.indexes}
	runtime.SetFinalizer(res, resultsFinalizer)
	return res
}

// Free free the resource allocated in the C layer.
func (results *ResultsHash) Free() {
	if results.CPtr != nil {
		C.ResultsHashFree(results.CPtr)
		results.CPtr = nil
	}
}

// Count returns the number of results
func (results *ResultsHash) Count() int {
	return int(results.CPtr.count)
}

/* Metric Getters */

// evaluateAll walks the graph of each component the results have not yet
// walked. Unless the data set was created with its properties named, a
// component's graph is walked only when one of its properties is first read,
// so DeviceIdByIndex, which reads the result items, calls this first. It
// walks nothing when no graph is left to walk.
func (results *ResultsHash) evaluateAll() error {
	exp := NewException()
	C.ResultsEvaluateAll(&results.CPtr.b.b, exp.CPtr)
	if !exp.IsOkay() {
		return messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return nil
}

// DeviceId returns the unique device id. This matches the C API
// fiftyoneDegreesHashGetDeviceIdFromResults.
func (results *ResultsHash) DeviceId() (id string, err error) {
	var idCStr []C.char
	const idCStrSize = 50
	idCStr = make([]C.char, idCStrSize)
	exp := NewException()
	C.HashGetDeviceIdFromResults(
		results.CPtr, &idCStr[0], idCStrSize, exp.CPtr)

	// Check exception
	if !exp.IsOkay() {
		return "", messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return C.GoString(&idCStr[0]), nil
}

// DeviceIdByIndex returns the unique device id of a result pointed by a index.
func (results *ResultsHash) DeviceIdByIndex(
	index uint32) (id string, err error) {
	if index >= uint32(results.Count()) {
		return "", fmt.Errorf(
			"index %d is out of range. Only %d results available",
			index, results.Count())
	}
	if err := results.evaluateAll(); err != nil {
		return "", err
	}

	cResults := (*results.CResults).([]C.ResultHash)
	dataSet := (*C.DataSetHash)(results.CPtr.b.b.dataSet)
	var idCStr []C.char
	const idCStrSize = 50
	idCStr = make([]C.char, idCStrSize)
	exp := NewException()
	C.HashGetDeviceIdFromResult(
		dataSet, &cResults[index], &idCStr[0], idCStrSize, exp.CPtr)

	// Check exception
	if !exp.IsOkay() {
		return "", messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return C.GoString(&idCStr[0]), nil
}

// resultMetrics are match metrics as the C library gives them, for one result
// or added up over every result.
type resultMetrics struct {
	method       C.HashMatchMethod
	difference   C.int32_t
	drift        C.int32_t
	iterations   C.int32_t
	matchedNodes C.int32_t
}

// metricsOfResult gives the match metrics of the result at index, from the C
// library, which walks every graph not yet walked first. A walk that fails
// gives an error, as does an index that is not that of a result. A graph
// whose walk failed is not walked again, so its result then reads as one
// that matched nothing.
func (results *ResultsHash) metricsOfResult(index uint32) (resultMetrics, error) {
	var m resultMetrics
	if index >= uint32(results.Count()) {
		return m, fmt.Errorf(
			"index %d is out of range. Only %d results available",
			index, results.Count())
	}
	exp := NewException()
	C.ResultsHashGetMatchMetricsForResult(results.CPtr, C.uint32_t(index),
		&m.method, &m.difference, &m.drift, &m.iterations, &m.matchedNodes,
		exp.CPtr)
	if !exp.IsOkay() {
		return resultMetrics{}, messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return m, nil
}

// totalMetrics gives the match metrics added up over every result, from the
// C library, which walks every graph not yet walked first. The C library
// gives zeros when a walk fails. The totals have no error to return, so on
// that read the metrics the results hold are added up here instead, being
// those of the graphs walked before the one that failed.
func (results *ResultsHash) totalMetrics() resultMetrics {
	var m resultMetrics
	exp := NewException()
	C.ResultsHashGetMatchMetrics(results.CPtr, &m.method, &m.difference,
		&m.drift, &m.iterations, &m.matchedNodes, exp.CPtr)
	if exp.IsOkay() {
		return m
	}
	m = resultMetrics{method: C.FIFTYONE_DEGREES_HASH_MATCH_METHOD_NONE}
	cResults := (*results.CResults).([]C.ResultHash)
	for i := 0; i < int(results.CPtr.count); i++ {
		r := &cResults[i]
		if r.method > m.method {
			m.method = r.method
		}
		m.difference += r.difference
		m.drift += r.drift
		m.iterations += r.iterations
		m.matchedNodes += r.matchedNodes
	}
	return m
}

// Iterations returns the number of iterations carried out in order to find
// a match, added up over every result. A graph that cannot be read counts as
// one that matched nothing, and the read whose walk fails counts only the
// graphs walked before it.
func (results *ResultsHash) Iterations() int32 {
	return int32(results.totalMetrics().iterations)
}

// IterationsByIndex returns the number of iterations carried out in order
// to find a match of a result pointed by an index.
func (results *ResultsHash) IterationsByIndex(index uint32) (int32, error) {
	m, err := results.metricsOfResult(index)
	return int32(m.iterations), err
}

// Drift returns the drift of every result added together, each result's drift
// being how far, in character positions, the substring's hashes were found
// from where they were expected. A graph that cannot be read counts as one
// that matched nothing, and the read whose walk fails counts only the graphs
// walked before it.
func (results *ResultsHash) Drift() int32 {
	return int32(results.totalMetrics().drift)
}

// DriftByIndex returns the drift for a matched substring of a result pointed
// by an index.
func (results *ResultsHash) DriftByIndex(index uint32) (int32, error) {
	m, err := results.metricsOfResult(index)
	return int32(m.drift), err
}

// Difference returns the total difference between the results returned and
// the target User-Agent. A graph that cannot be read counts as one that
// matched nothing, and the read whose walk fails counts only the graphs
// walked before it.
func (results *ResultsHash) Difference() int32 {
	return int32(results.totalMetrics().difference)
}

// DifferenceByIndex returns the difference between the result pointed by a
// index and the target User-Agent.
func (results *ResultsHash) DifferenceByIndex(index uint32) (int32, error) {
	m, err := results.metricsOfResult(index)
	return int32(m.difference), err
}

// MatchedNodes returns the number of hash nodes matched within the evidence.
// A graph that cannot be read counts as one that matched nothing, and the
// read whose walk fails counts only the graphs walked before it.
func (results *ResultsHash) MatchedNodes() int32 {
	return int32(results.totalMetrics().matchedNodes)
}

// Method returns the method used to determine the match result, being the
// highest any result used. A graph that cannot be read counts as one that
// matched nothing, and the read whose walk fails counts only the graphs
// walked before it.
func (results *ResultsHash) Method() MatchMethod {
	return cMethodMap[results.totalMetrics().method]
}

// MethodByIndex returns the method use to determine a match result pointed
// by a index.
func (results *ResultsHash) MethodByIndex(index uint32) (MatchMethod, error) {
	m, err := results.metricsOfResult(index)
	if err != nil {
		return None, err
	}
	return cMethodMap[m.method], nil
}

// errTraceNotBuilt is the error TraceByIndex returns. The C library records
// the route through a graph only in a debug build, which this package does
// not compile.
var errTraceNotBuilt = errors.New("the route through the graph is not " +
	"recorded, as the C library records it only in a debug build, which " +
	"this package does not compile")

// Trace returns an empty string, as the route through the graph is not
// recorded. TraceByIndex says why with an error.
//
// Deprecated: The C library records the route only in a debug build, which
// this package does not compile.
func (results *ResultsHash) Trace() string {
	return ""
}

// TraceByIndex returns an error saying the route through the graph is not
// recorded, as the C library records it only in a debug build, which this
// package does not compile.
func (results *ResultsHash) TraceByIndex(index uint32) (string, error) {
	return "", errTraceNotBuilt
}

// UserAgents returns number of User-Agents that were used in the results.
func (results *ResultsHash) UserAgents() uint32 {
	return uint32(results.CPtr.count)
}

// UserAgent return the user agent of a result pointed by a given index. The
// C library gives it, walking every graph not yet walked first, and a walk
// that fails gives an error. A graph whose walk failed is not walked again.
func (results *ResultsHash) UserAgent(index int) (string, error) {
	if index < 0 || index >= results.Count() {
		return "", fmt.Errorf(
			"index %d is out of range. Only %d results available",
			index, results.Count())
	}
	exp := NewException()
	agent := C.ResultsHashGetMatchedUserAgent(results.CPtr, C.uint32_t(index),
		exp.CPtr)
	if !exp.IsOkay() {
		return "", messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return C.GoString(agent), nil
}

// HasValuesByIndex returns whether the last detection returns any matched value
// for a given property index. This matches the C API
// fiftyoneDegreesResultsHashGetHasValues
func (results *ResultsHash) HasValuesByIndex(
	requiredPropertyIndex int) (hasValues bool, err error) {
	exp := NewException()
	r := C.ResultsHashGetHasValues(
		results.CPtr, C.int(requiredPropertyIndex), exp.CPtr)

	// Check exception
	if !exp.IsOkay() {
		return false, messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return bool(r), nil
}

// HasValuesByIndex returns whether the last detection returns any matched value
// for a given property name.
func (results *ResultsHash) HasValues(
	propertyName string) (hasValues bool, err error) {
	index := results.RequiredPropertyIndexFromName(propertyName)
	v, e := results.HasValuesByIndex(index)
	if e != nil {
		return false, e
	}
	return v, nil
}

// NoValueReasonMessageByIndex returns the no value message of a given property
// index. This matches a combination of the C APIs
// fiftyoneDegreesResultsNoValueReason and
// fiftyoneDegreesResultsHashGetNoValueReasonMessage
func (results *ResultsHash) NoValueReasonMessageByIndex(
	requiredPropertyIndex int) (message string, err error) {
	exp := NewException()
	reason := C.ResultsHashGetNoValueReason(
		results.CPtr, C.int(requiredPropertyIndex), exp.CPtr)

	// Check exception
	if !exp.IsOkay() {
		return "", messageError(C.ExceptionGetMessage(exp.CPtr))
	}

	// Get no value reason message
	m := C.ResultsHashGetNoValueReasonMessage(reason)

	return C.GoString(m), nil
}

// NoValueReasonMessage returns the no value message of a given property
// name.
func (results *ResultsHash) NoValueReasonMessage(
	propertyName string) (message string, err error) {
	index := results.RequiredPropertyIndexFromName(propertyName)
	reason, e := results.NoValueReasonMessageByIndex(index)
	if e != nil {
		return "", e
	}
	return reason, nil
}

// Values returns each value the detection gives for the property at the
// required property index, being its place among the names the manager was
// created with, in the order ValuesStringByIndex joins them. An index
// outside those names, or one the data set has no property for, gives no
// values. This matches the C API fiftyoneDegreesResultsHashGetValues.
func (results *ResultsHash) Values(
	requiredPropertyIndex int) (values []string, err error) {
	dataSet := (*C.DataSetHash)(results.CPtr.b.b.dataSet)
	available := dataSet.b.b.available
	if requiredPropertyIndex < 0 || requiredPropertyIndex >=
		int(C.PropertiesGetRequiredPropertyCount(available)) ||
		C.PropertiesGetAvailableIndex(
			available, C.int(requiredPropertyIndex)) < 0 {
		return nil, nil
	}
	exp := NewException()
	C.fiftyoneDegreesResultsHashGetValues(
		results.CPtr, C.int(requiredPropertyIndex), exp.CPtr)
	if !exp.IsOkay() {
		return nil, messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	// The C library holds each value as a string in the results' list of
	// value items, which stays until the results are next used.
	count := int(results.CPtr.values.count)
	if count == 0 {
		return nil, nil
	}
	items := unsafe.Slice(results.CPtr.values.items, count)
	values = make([]string, 0, count)
	for _, item := range items {
		value := (*C.fiftyoneDegreesString)(unsafe.Pointer(item.data.ptr))
		if value != nil {
			values = append(values, C.GoString(&value.value))
		}
	}
	return values, nil
}

// valuesStringWithSize returns a string of all values resulted from a detection.
// using a default size for the buffer used to hold return string. If size is
// smaller than actual, this reattempt with the actual size. If there are
// multiple values, they are separated by the specified separator.
func valuesStringWithSize(
	results *ResultsHash,
	requiredPropertyIndex int,
	defaultSize uint64,
	separator string) (value string, err error) {
	// Create slice based on a certain size. This size will be updated
	// if the actual size is higher.
	var buffer []C.char
	cSeparator := C.CString(separator)
	defer C.free(unsafe.Pointer(cSeparator))
	exp := NewException()

	actualSize := uint64(0)
	for ok := true; ok; {
		buffer = make([]C.char, defaultSize)
		actualSize = uint64(C.ResultsHashGetValuesStringByRequiredPropertyIndex(
			results.CPtr,
			C.int(requiredPropertyIndex),
			&buffer[0],
			C.size_t(defaultSize),
			cSeparator,
			exp.CPtr))

		// Check exception
		if !exp.IsOkay() {
			return "", messageError(C.ExceptionGetMessage(exp.CPtr))
		}
		if ok = actualSize > defaultSize; ok {
			// Add 1 for the null terminator
			defaultSize = actualSize + 1
		}
	}

	return C.GoString(&buffer[0]), nil
}

// valuesStringDefaultSize is the buffer a value is first read into. A longer
// value is read again into a buffer of its own length.
const valuesStringDefaultSize = 50

// ValuesString returns a string of all values resulted from a detection.
// If there are multiple values, they are separated by the specified separator.
// The name is looked up in the table of the names the manager was created
// with, and the value is read by its index. A name not among them, or one the
// data set has no property for, gives an empty string.
func (results *ResultsHash) ValuesString(
	propertyName string,
	separator string) (value string, err error) {
	index := results.indexes.index(propertyName)
	if index < 0 {
		return "", nil
	}
	return results.ValuesStringByIndex(index, separator)
}

// ValuesStringByIndex returns a string of all values for the property at the
// required property index, being its place among the names the manager was
// created with, which a reload does not change. If there are multiple values,
// they are separated by the specified separator. An index outside those
// names, or one the data set has no property for, gives an empty string.
func (results *ResultsHash) ValuesStringByIndex(
	requiredPropertyIndex int,
	separator string) (value string, err error) {
	// The data set may have no property at the index, because a name it does
	// not have keeps its place among the names given, and a reload can change
	// which names it has. The C library's read by name checks for that and
	// gives no value, where its read by index raises an index out of range
	// error, so the check is made here.
	dataSet := (*C.DataSetHash)(results.CPtr.b.b.dataSet)
	if C.PropertiesGetAvailableIndex(
		dataSet.b.b.available, C.int(requiredPropertyIndex)) < 0 {
		return "", nil
	}
	return valuesStringWithSize(
		results, requiredPropertyIndex, valuesStringDefaultSize, separator)
}

// AvailableProperties returns a list of available properties. The index
// of this property can be used obtain further details about the property.
// With properties named, these are the names given, in the order given,
// including any the data set has no property for, as the index of each is
// its place among the names given.
func (results *ResultsHash) AvailableProperties() []string {
	dataSet := (*C.DataSetHash)(results.CPtr.b.b.dataSet)
	cAvailable := dataSet.b.b.available
	availableCount := int(C.PropertiesGetRequiredPropertyCount(cAvailable))
	a := make([]string, 0, availableCount)
	// Loop through the C available properties list and add it to the
	// new Go available array.
	for i := 0; i < availableCount; i++ {
		name := C.PropertiesGetNameFromRequiredIndex(cAvailable, C.int(i))
		a = append(a, C.GoString(&name.value))
	}
	return a
}

// PropertyName returns the name of a property at a given index.
func (results *ResultsHash) PropertyName(
	requiredPropertyIndex int) string {
	dataSet := (*C.DataSetHash)(results.CPtr.b.b.dataSet)
	cAvailable := dataSet.b.b.available
	n := C.PropertiesGetNameFromRequiredIndex(
		cAvailable, C.int(requiredPropertyIndex))
	return C.GoString(&n.value)
}

// RequiredPropertyIndexFromName returns the required index of a property
// using its name, being its place among the names the manager was created
// with, or with no names, among the names of the first data file loaded, or -1
// for a name not among them. The names are looked up in a table built when
// the manager was created, never in the data set.
func (results *ResultsHash) RequiredPropertyIndexFromName(
	propertyName string) int {
	return results.indexes.index(propertyName)
}

/* Detections */
// MatchUserAgent performs a detection on an User-Agent string. This matches
// the C API fiftyoneDegreesResultsHashFromUserAgent.
func (results *ResultsHash) MatchUserAgent(ua string) error {
	cUserAgent := C.CString(ua)
	defer C.free(unsafe.Pointer(cUserAgent))
	e := NewException()
	C.ResultsHashFromUserAgent(
		results.CPtr,
		cUserAgent,
		C.strlen(cUserAgent),
		e.CPtr)

	// Check exception
	if !e.IsOkay() {
		return messageError(C.ExceptionGetMessage(e.CPtr))
	}

	return nil
}

// MatchEvidence performs a detection on evidence encapsulated in a EvidenceHash
// object. This matches the C API fiftyoneDegreesResultsHashFromEvidence.
func (results *ResultsHash) MatchEvidence(e *Evidence) error {
	exp := NewException()
	C.ResultsHashFromEvidence(
		results.CPtr,
		e.CPtr,
		exp.CPtr)
	// Check exception
	if !exp.IsOkay() {
		return messageError(C.ExceptionGetMessage(exp.CPtr))
	}
	return nil
}

// MatchDeviceId performs a detection on a given device id. This matches
// the C API fiftyoneDegreesResultsHashFromDeviceId
func (results *ResultsHash) MatchDeviceId(id string) error {
	exp := NewException()
	cDeviceId := C.CString(id)
	defer C.free(unsafe.Pointer(cDeviceId))
	C.ResultsHashFromDeviceId(
		results.CPtr,
		cDeviceId,
		C.strlen(cDeviceId),
		exp.CPtr)

	// Check exception
	if !exp.IsOkay() {
		return messageError(C.ExceptionGetMessage(exp.CPtr))
	}

	return nil
}

// GetResponseHeaders construct a map of Headers and their values to be set
// in a HTTP response.
func (results *ResultsHash) ResponseHeaders(
	manager *ResourceManager) (headers map[string]string, err error) {
	// Loop through all pre-obtained list of SetHeaders
	wrkHeaders := make(map[string]string)
	for header, properties := range manager.setHeaders {
		headerValues := make([]string, 0)
		for _, property := range properties {
			has, err := results.HasValues(property)
			if err != nil {
				return nil, err
			}
			if has {
				val, err := results.ValuesString(property, ",")
				if err != nil {
					return nil, err
				} else if val != "Unknown" {
					vals := strings.Split(val, ",")
					for _, curVal := range vals {
						if sliceContains(headerValues, curVal) == false {
							headerValues = append(headerValues, curVal)
						}
					}
				}
			}
		}
		// Only add header if value is not an empty string
		if len(headerValues) > 0 {
			headerValue := ""
			for i, val := range headerValues {
				if i > 0 {
					headerValue += fmt.Sprintf(",%s", val)
				} else {
					headerValue += val
				}
			}
			wrkHeaders[header] = headerValue
		}
	}
	return wrkHeaders, nil
}

// Check if a slice of strings contains another string
func sliceContains(s []string, e string) bool {
	for _, a := range s {
		if a == e {
			return true
		}
	}
	return false
}

// ResponseHeaders constructs the response header and use the input
// response writer to write the headers to the response.
func (results *ResultsHash) SetResponseHeaders(
	w http.ResponseWriter, manager *ResourceManager) error {
	responseHeaders, err := results.ResponseHeaders(manager)
	if err != nil {
		return err
	}

	for header, value := range responseHeaders {
		w.Header().Set(header, value)
	}
	return nil
}
