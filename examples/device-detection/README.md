# 51Degrees Device Detection Engines Examples

![51Degrees](https://raw.githubusercontent.com/51Degrees/51degrees-go/main/.github/images/logo-160.png "Data rewards the curious") **Examples for Device Detection in Go**

## Introduction

This directory contains examples of how to use module [device-detection-go](https://github.com/51Degrees/51degrees-go/tree/main/device-detection)

## Pre-requisites
To run the examples under `dd`, `onpremise`, `web` and `uach` you will need a data file and example evidence for some of the tests. The cloud examples under `cloud` need neither, nor a C compiler, but need a Resource Key, as the table below says. The [data](https://github.com/51Degrees/data) repository, which is the `cxx/data` submodule of this repository, links to both. To download them into `cxx/data/device-detection`, run one of these from the repository root.

```
sh cxx/data/get-data-files.sh 51Degrees-LiteV4.1.hash "20000 Evidence Records.yml"
```

```
./cxx/data/get-data-files.ps1 51Degrees-LiteV4.1.hash "20000 Evidence Records.yml"
```

The examples under `dd` and `onpremise` also download a file that is missing, by running the same script for that file.

### Software

In order to use device-detection-examples-go the following are required:
- A C compiler that support C11 or above (Gcc on Linux, Clang on MacOS and MinGW-x64 on Windows)
- libatomic - which usually come with default Gcc, Clang installation

### Windows

If you are on Windows, make sure that:
- The path to the `MinGW-x64` `bin` folder is included in the `PATH`. By default, the path should be `C:\msys64\ucrt64\bin`
- Go environment variable `CGO_ENABLED` is set to `1`
```
go env -w CGO_ENABLED=1
```

## Examples

- All examples under `dd` / `onpremise` directories are console program examples and are run using `go run`, except `onpremise/getting_started_web`, which is a web application and listens on the same port as `web` and `uach`.
- Example under the `web` and `uach` directories are Go web applications that can also be run using `go run`. Each listens on port 5151, or on the port `_51DEGREES_EXAMPLE_HTTP_PORTS` gives.
- The examples under `cloud` call the 51Degrees cloud service. `getting_started` and `tac_lookup` are console programs. `getting_started` reads the options file `getting_started.json` from beside its source, so it runs from any folder, such as this one, where an IDE runs it. A copy of the file in the folder it runs in is not read. A program built with `-trimpath`, or run where its source is not present, reads the file from the folder it runs in instead. It prints which file it reads. `getting_started_web` is a web application that listens on the same port as `web` and `uach`.

Below is a table that describes the examples:

| Example                                                      | Description                                                                                                                                                                                                                                                                                                                    |
|--------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| dd/getting_started/getting_started.go                        | A simple example that shows how to initialize a resource manager and perform device detection on User-Agent strings.                                                                                                                                                                                                           |
| dd/match_device_id/match_device_id.go                        | A simple example that shows how to perform device detection using Device Id.                                                                                                                                                                                                                                                   |
| dd/match_metrics/match_metrics.go                            | A simple example that shows how to access match metrics.                                                                                                                                                                                                                                                                       |
| dd/offline_processing/offline_processing.go                  | An example that shows how to process through User-Agents stored in a file, and output detection results and metrics to a local file for further evaluation.
| dd/performance/performance.go                                | An example perform performance benchmarking of our device detection solution and output the benchmark to a report file. Output file is `performance_report.log` in the working directory.                                                                                                                                      |
| dd/reload_from_file/reload_from_file.go                      | An example that demonstrates how a data file can be reloaded while serving device detection requests.                                                                                                                                                                                                                          |
| dd/reload_from_memory/reload_from_memory.go                  | An example that makes a resource manager from a data file held in memory and reloads it from a newer one held in memory, as an application that downloads data files does without writing them to disk. |
| dd/strongly_typed/strongly_typed.go                          | An example that reads each property's value as its Go type (bool, int, string or a list), and shows the properties only the Enterprise data file has.                                                                                                                                                                          |
| web/web_integration.go                                       | An example of how `device-detection-go` can be used in a web application.                                                                                                                                                                                                                                                      |
| uach/uach.go                                                 | An example of how `User Agent Client Hints (UACH)` can be requested by the `Device Detection` engine and how they can be used as evidence to perform a detection. Please also read the comment at the top of the example file `uach.go` which also provides a greater details on usage of UACH with `Device Detection` engine. |
| onpremise/update_polling_interval/update_polling_interval.go | A demo of a higher level onpremise Engine API to do device detection and do automatic polling for the data file update                                                                                                                                                                                                         |
| onpremise/reload_from_file/reload_from_file.go               | An example that loads the data file again with the onpremise Engine's RefreshData, as an application does after it has replaced the file, while other goroutines perform device detections                                                                                                                                     |
| onpremise/performance/performance.go                         | Performance tests implemented using onpremise Engine API                                                                                                                                                                                                                                                                       |
| onpremise/metadata/metadata.go                               | An example listing the Evidence keys the engine reads, each component with its profiles and properties, each property's description and values, and the values of the profiles an iPhone is matched to. |
| onpremise/getting_started_web/main.go                        | A web application that detects each visitor's device with the on-premise engine, through the Pipeline's web middleware. Its page shows the properties, the evidence used, and the response headers, and updates the properties with what a script finds in the browser. |
| cloud/getting_started/main.go                                | An example that gets Device Detection properties from the 51Degrees cloud service through a Pipeline built from the options file `getting_started.json`. It needs a Resource Key in `_51DEGREES_RESOURCE_KEY`, and no data file or C compiler. Run with no key, it says where to create one and ends without an error. |
| cloud/getting_started_web/main.go                            | A web application that detects each visitor's device with the 51Degrees cloud service, through the Pipeline's web middleware. Its page shows the properties, the evidence used, and the response headers, and updates the properties with what a script finds in the browser. It needs a Resource Key in `_51DEGREES_RESOURCE_KEY`, and no data file or C compiler. Run with no key, it says where to create one and ends without an error. |
| cloud/tac_lookup/main.go                                     | An example that lists the devices that match each of two TACs (Type Allocation Codes) through the 51Degrees cloud service, with each device's HardwareVendor, HardwareName and HardwareModel. TAC lookup needs a paid subscription and a Resource Key that includes it, in `_51DEGREES_RESOURCE_KEY`, and no data file or C compiler. Run with no key, or with one that does not include TAC lookup, it says what is missing and where to get it, and ends without an error. |
## Run examples

In a clone of this repository, the `go.work` at its root makes the examples use the code in the repository, so they run with no settings. Copied out of it, they use the published module their `go.mod` names, as your own code would.

```
go run ./[dd/onpremise]/example_dir
go run ./web
go run ./uach
go run ./onpremise/getting_started_web
go run ./cloud/getting_started_web
cd cloud/getting_started && go run .
cd cloud/tac_lookup && go run .
```
For further details of how to run each example, please read more in the comment section located at the top of each example file.

The examples under `dd` and `onpremise` use the free Lite data file and the free Evidence file unless the `_51DEGREES_DD_PATH` and `_51DEGREES_EVIDENCE_YAML` environment variables name others, such as an Enterprise data file. A test or your own code can set them to supply a file. The variables are in the [list of environment variable names](../../environment-variables.md).
