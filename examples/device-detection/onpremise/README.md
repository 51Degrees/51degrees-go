# onpremise package examples

`onpremise` package provides higher-level API for both device detection and automatic data file updates. 

## update_polling_interval

Demonstrates how to set up periodic data file updates by either polling the 51degrees [distributor](https://51degrees.com/documentation/_services__distributor.html?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=examples-onpremise-readme.md&utm_term=update_polling_interval) server or a custom URL. 

To run the example, execute the following command from `examples/device-detection`:

```bash
_51DEGREES_LICENSE_KEY=my_license_key go run ./onpremise/update_polling_interval
```

When the license key holds several products, the engine asks for the product of the data file it has loaded. To ask for another product, give its name with `-product`. To download from another address that answers as the Distributor does, give it with `-url`.

```bash
_51DEGREES_LICENSE_KEY=my_license_key go run ./onpremise/update_polling_interval -product V4TAC -url https://example.com/api/v2/download
```

# onpremise API Usage

#### Create config
```go
    config := dd.NewConfigHash(dd.Balanced)
```

#### Create engine
```go
    e, err := New(
                WithConfigHash(config),
                WithDataUpdateUrl("datafileUrl.com/myFile.gz"),
				WithDataFile("51Degrees-LiteV4.1.hash"),
         )
```

#### Process
```go
resultsHash, err := e.Process(
        []Evidence{
			{
				Prefix: dd.HttpHeaderString, 
				Key:    "Sec-Ch-Ua-Arch",
				Value:  "x86",
			},
			{
				Prefix: dd.HttpHeaderString, 
				Key:    "Sec-Ch-Ua-Model",
				Value:  "Intel",
			},
		}
)

```

#### Get values
```go

browser, err := resultsHash.ValuesString("BrowserName", ",")
	if err != nil {
		log.Fatalf("Failed to get BrowserName: %v", err)
	}
```

#### Dont forget to free memory
```go
 defer resultsHash.Free()
```

### Options

#### WithConfigHash sets config for hash matching algorithm
default is Balanced profile
* Possible config profiles are: Default, LowMemory, BalancedTemp, Balanced, HighPerformance, InMemory

```go
    WithConfigHash(configHash *dd.ConfigHash) EngineOptions
```

#### WithDataFile Provides existing datafile
##### required option
* path - path to the datafile
```go
    WithDataFile(path string) EngineOptions
```

#### WithDataUpdateUrl Provides datafile update url
* url - url to the datafile
```go
    WithDataUpdateUrl(url string) EngineOptions
```

#### WithPollingInterval Provides polling interval for data file fetching
* seconds - polling interval in seconds
```go
   WithPollingInterval(seconds int) EngineOptions
```

#### WithRandomization Provides the maximum random time added to each polling interval
* seconds - maximum random time in seconds, default 600 (10 minutes). A new
  time from 0 up to this maximum is drawn for each interval, so that several
  servers with the same setting do not fetch the data file at the same time.
  0 adds nothing.
```go
    WithRandomization(seconds int) EngineOptions
```

#### WithLogging Enables or disables logger
* enable - true or false
```go
    WithLogging(enabled bool) EngineOptions
```

#### WithCustomLogger Provides custom logger
* logger - custom logger
  * Logger muster implement LogWriter interface
```go
    WithCustomLogger(logger LogWriter) EngineOptions
```

#### WithProduct sets the product to use when pulling the data file
The product is named as the Distributor spells it, such as `V4TAC`, and every request asks for it. It is added as the `Product` query parameter to the default data file url, and to a url that `WithDataUpdateUrl` gives unless that url names a product already. When no product is set, the first request names none, and when the license key holds several products the engine asks for the product of the data file it has loaded. A 300 (Multiple Choices) answer to a request that names a product is an error.
```go
    WithProduct(product string) EngineOptions
```

#### WithLicenseKey sets the license key to use when pulling the data file
this option can only be used when using the default data file url from 51Degrees, it will be appended as a query parameter
```go
    WithLicenseKey(key string) EngineOptions
```

#### WithFileWatch enables or disables file watching
in case 3rd party updates the data file on file system
engine will automatically reload the data file when its published date is later than that of the data loaded
call `RefreshData` on the engine to load the file whatever its published date
default is true
```go
    WithFileWatch(enabled bool) EngineOptions
```

#### WithAutoUpdate enables or disables auto update
default is true
if enabled, engine will automatically pull the data file from the distributor
if disabled, engine will not pull the data file from the distributor
WithDataUpdateUrl and WithLicenseKey are then used only by WithUpdateOnStart and by `CheckForUpdate`, which checks for a newer data file when the application calls it

```go
    WithAutoUpdate(enabled bool) EngineOptions
```

#### WithUpdateCallback registers a callback that each check for an update reports to
* fn - called once each check ends, with the data file's path and a status
  named as the .NET data update service names it, such as
  `AUTO_UPDATE_SUCCESS`, `AUTO_UPDATE_NOT_NEEDED` or
  `AUTO_UPDATE_REFRESH_FAILED`
* the update on start-up, each pull and each change the file watcher sees
  are reported. A callback that panics is logged, apart from the update on
  start-up, where New returns the panic as an error

```go
    WithUpdateCallback(fn func(common_go.UpdateComplete)) EngineOptions
```

#### WithTempDataCopy enables or disables creating a temp copy of the data file
default is true
* if enabled, engine will create a temp copy of the data file and use it to initialize the manager
* if disabled, engine will use the original data file to initialize the manager
this is useful when 3rd party updates the data file on file system

```go
    WithTempDataCopy(enabled bool) EngineOptions
```

#### WithProperties sets which properties are gonna be checked
default is an empty array (all properties will be checked)

```go
    WithProperties(properties []string) EngineOptions
```

#### SetTempDataDir sets the directory to store the temp data file
default is system temp directory

```go
    SetTempDataDir(dir string) EngineOptions
```

