# 51Degrees Pipeline API

![51Degrees](https://raw.githubusercontent.com/51Degrees/51degrees-go/main/.github/images/logo-160.png "Data rewards the curious") **Pipeline API** for Go

[Developer Documentation](https://51degrees.com/documentation/_pipeline_api__concepts__pipeline_basics.html?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=readme.md&utm_term=developer-documentation "developer documentation")
| [![Go Reference](https://pkg.go.dev/badge/github.com/51Degrees/51degrees-go/pipeline/v4.svg)](https://pkg.go.dev/github.com/51Degrees/51degrees-go/pipeline/v4)

## Introduction

This repository contains the Go implementation of the 51Degrees Pipeline API.
The Device Detection and IP Intelligence modules in this repository use it, and each
has an on-premise engine that you can add to a Pipeline.

The [specification](https://github.com/51Degrees/specifications/blob/main/pipeline-specification/README.md)
is also available on GitHub and is recommended reading if you wish to understand
the concepts and design of this API.

## Dependencies

Go 1.22 or later is required.

The implementation favors the standard library: `log/slog` for logging,
`encoding/json` for configuration, and `net/http` for HTTP and the web
integration. The one third-party dependency is
[`fsnotify`](https://github.com/fsnotify/fsnotify), used to watch data files for
changes. The *did* package reads the envelope of a 51Did with the OWID parser
from [`owid-go`](https://github.com/SWAN-community/owid-go), held in
`did/internal/owid` under its Apache 2.0 license, so it needs no other module.

The [tested versions](https://51degrees.com/documentation/_product_summaries__tested_versions.html?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=readme.md&utm_term=tested-versions)
page shows the versions that are currently tested against. The software may run
fine against other versions, but additional caution should be applied.

## Packages

- **core** - The core Pipeline classes such as Pipeline, FlowData, FlowElement
  and Evidence, along with the Pipeline builder and configuration support.
  - *core/typedmap* - The type-safe container used for typed access to results.
- **engines** - Functionality for Aspect Engines, a specialized Flow Element
  with additional features such as caching and data updates.
  - *engines/cache* - The sharded LRU result cache.
  - *engines/dataupdate* - The Data Update Service.
  - *engines/missingproperty* - Missing Property reporting.
- **cloud** - Functionality for making requests to the 51Degrees cloud.
  - *cloud/requestengine* - The Cloud Request Engine, which makes requests to the
    51Degrees cloud service.
  - *cloud/aspectengine* - The base for Cloud Aspect Engines, which deserialize
    the cloud response into typed data.
  - *cloud/humanconfidence* - The Human Confidence Engine, which gives
    HumanConfidence and HumanConfidenceSource and redeems a sealed Human
    Confidence result. See [Human Confidence](#human-confidence).
  - *cloud/browserderived* - The Cloud Aspect Engine for the browserderived
    Element. Its JavaScript Properties are the browser tests. The JSON
    Builder lists them and the client script runs them.
- **elements** - Common Flow Elements used by multiple other packages.
  - *elements/sequence* - Tracks the session id and callback sequence.
  - *elements/jsonbuilder* - Serializes Flow Data into JSON.
  - *elements/javascriptbuilder* - Packages the JSON into client-side JavaScript.
  - *elements/setheaders* - Gathers HTTP response headers to request more Evidence.
  - *elements/usagesharing* - Shares anonymized usage data with 51Degrees.
  - *elements/translation* - Translates values using YAML translation sources.
  - *elements/derivedproperty* - Derives new properties from other elements' properties, following the rules in YAML or JSON scripts, such as HumanConfidence and IsGdpr.
  - *elements/agentsignature* - Checks the HTTP Message Signature an automated
    agent sends under the IETF Web Bot Auth protocol. Its own client
    fetches key directories directly and uses no proxy from the environment.
    Where outbound HTTPS must go through a proxy, give it a client of your
    own in code with `SetHTTPClient`. With a client of your own, a host name
    that resolves to an address that may not be fetched counts as a failed
    fetch, so it is logged as a warning.
- **did** - Reads a 51Did, the 51Degrees identifier, and exposes each of its
  fields by name. Its client verifies a 51Did with the remote server and
  redeems a sealed creator context result, and its Human Confidence client
  redeems a sealed Human Confidence result without a Pipeline.
- **web** - The `net/http` web integration (middleware and intercepted endpoints).

## Installation

Reference the module directly:

```
go get github.com/51Degrees/51degrees-go/pipeline/v4
```

Then import the packages you need, for example:

```go
import (
    "github.com/51Degrees/51degrees-go/pipeline/v4/core"
    "github.com/51Degrees/51degrees-go/pipeline/v4/web"
)
```

## Examples

There are several examples available that demonstrate how to make use of the
Pipeline API in isolation. These are described in the table below.
If you want examples that demonstrate how to use 51Degrees products such as
device detection, then these are available in this repository's
[examples](../examples) folder and on our [website](https://51degrees.com/documentation/_device_detection__examples__index.html?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=readme.md&utm_term=examples).

| Example                                                  | Description |
|----------------------------------------------------------|-------------|
| [1. Simple Flow Element](../examples/pipeline/1_simple_element)       | Shows how to create a custom Flow Element that returns a star sign based on a supplied date of birth. |
| [2. On-Premise Engine](../examples/pipeline/2_onpremise_engine)       | Shows how to modify the simple element to make use of the 'engine' functionality and use a custom data file to map dates to star signs rather than relying on hard-coded data. |
| [3. Client-side evidence](../examples/pipeline/3_clientside_evidence) | Shows how to modify the simple element to request the date of birth from the user using client-side JavaScript. |
| [4. Cloud Engine](../examples/pipeline/4_cloud_engine)                | Shows how to modify the simple element to perform the star sign lookup via a cloud service rather than locally. |
| [5. Usage Sharing](../examples/pipeline/5_usage_sharing)              | Shows how to share usage with 51Degrees, configured from an options file. This helps us to keep our products up to date and accurate. |
| [6. Result Caching](../examples/pipeline/6_caching)                   | Shows how the result caching feature works. |
| [7. Derived Property](../examples/pipeline/7_derived_property)        | Shows how the Derived Property Element computes a property from properties other elements have produced, with a script held in code, a script file beside the example and the same Pipeline built from a configuration file, and what a script gives when a source property is missing. |
| [Human Confidence gate](../examples/pipeline/human_confidence_gate) | Shows a Human Confidence gate in front of product pages and a price API, using only the standard library. A holding page gets a sealed value from the cloud, and the server redeems it with the License Key. With `_51DEGREES_GA4_MEASUREMENT_ID` and `_51DEGREES_GA4_API_SECRET` set, the holding page sends its GA4 client ID and session ID with the sealed value, and the server sends the level to GA4 as `derived_humanconfidence` on the page's `fod` event, through the Measurement Protocol. With no Resource Key, it says where to create one and ends without an error. |
| [Human Confidence JA4 gate](../examples/pipeline/human_confidence_ja4_gate) | Shows a Human Confidence gate for a host whose TLS terminator reports the visitor's JA4 and HTTP/2 settings. The server sends them to the cloud, with no holding page. |

Each example is a runnable program in [examples/pipeline](../examples/pipeline), a module of its own that uses
the published Pipeline module. For example, from that folder:

```
go run ./1_simple_element
```

The two Human Confidence gates take their keys from environment variables or as options. An option is used in
place of its variable, `_51DEGREES_RESOURCE_KEY` or `_51DEGREES_LICENSE_KEY`. The JA4 gate takes `-license-key` only.

```
go run ./human_confidence_gate -resource-key YOUR_RESOURCE_KEY -license-key YOUR_LICENSE_KEY
```

Other users of the computer may be able to see the options a program was started with, so use the variables on a
computer you share.

## Tests

The tests for each package live alongside the code and can be run with:

```
go test ./...
```

The race detector (`go test -race`) requires a working cgo toolchain, which may
not be available on all platforms.

## Web integration

The `web` package integrates the Pipeline into a `net/http` application.
`AssemblePipeline` builds a web-ready Pipeline, adding the Sequence, Set Headers,
JSON Builder and JavaScript Builder elements in the order required by the
specification (each can be disabled). The `Middleware` then populates Evidence
from each request, processes it, applies any response headers requested by the
Set Headers Element, exposes the result via `web.FromContext`, and serves the
intercepted client-side endpoints `/51Degrees.core.js` and `/51dpipeline/json`.
The script's callbacks carry a value from the script's address, such as
`?tenant=acme`, only where a Flow Element in the Pipeline accepts its key,
which is `query.tenant`. If you add a JavaScript Builder of your own, put it
after the Cloud Request Engine, which learns from the cloud service which keys
it accepts.

The Cloud Request Engine sends a cookie if its name starts with `51D_`, and a
parameter if its name starts with `51D_` or a Flow Element in the Pipeline
accepts its key. It leaves out your site's other cookies and parameters, the
Cookie and Request-Method headers, and the `authorization` and
`proxy-authorization` values. A `referer` goes without its query string and
fragment. The eight keys that `core.IsNeverPassedOn`
gives, such as `query.host`, aren't sent, whatever accepts them. The scheme of
the connection and the Forwarded, X-Origin-Proto, and X-Forwarded-Proto headers
are sent if the cloud service lists them. The engine accepts
the listed keys that it can send.

```go
pipeline, err := web.AssemblePipeline(web.PipelineConfig{}, myElements...)
if err != nil {
    log.Fatal(err)
}
defer pipeline.Close()

mw := web.NewMiddleware(pipeline)
http.ListenAndServe(":5151", mw.Handler(myAppHandler))

// Inside myAppHandler:
//   flowData, _ := web.FromContext(r.Context())
//   A Flow Data cannot be used by two goroutines at once, so copy the
//   values that work on another goroutine needs, and pass those:
//   device, _ := flowData.Get("device")
//   isMobile, _ := device.Get("ismobile")
//   go record(isMobile)
```

The example at [examples/pipeline/3_clientside_evidence](../examples/pipeline/3_clientside_evidence)
stands up the middleware and exercises the full client-side round-trip.

## Human Confidence

HumanConfidence says how confident the cloud service is that a person is
using the browser, as `High`, `Medium` or `Low`. HumanConfidenceSource says
how it was worked out: `Passive` from the request alone, or `Active` where the
browser also ran the 51Degrees browser tests. Both are in the `derived`
Element Data.

After the browser tests run, the page gets HumanConfidence sealed, so the
browser can't read or change it. The page sends it back to your server as the
`humanconfidence` parameter, which the web integration adds as the Evidence
`query.humanconfidence`. Add the Human Confidence Engine
(`cloud/humanconfidence`) after the Cloud Request Engine, and after any
Derived Property Element. On a request that carries a sealed result, the
Cloud Request Engine sends it in its one request, and the Human Confidence
Engine gives HumanConfidence the redeemed Value and HumanConfidenceSource
the source the cloud service gives. Your code only reads the two Properties
and never redeems anything itself. A sealed result redeems once, within 10
seconds, and needs the License Key of the same account set on the Cloud
Request Engine. Where it isn't redeemed, for any reason, HumanConfidence is
`Medium` and HumanConfidenceSource has no value, with a message that says
why.

A page whose request names HumanConfidence also gets the browser tests, so the
client script's complete handlers run later than they otherwise would, by the
time the tests take and one more request. The browser tests are the
JavaScript Properties of the `browserderived` Element. To have the client
script your server serves run them, add the browserderived Cloud Engine
(`cloud/browserderived`) after the Cloud Request Engine. A page can read
the first
response's Properties sooner through its change handlers.

Where a page sets a Content Security Policy, it must allow these for the
browser tests to run. Otherwise HumanConfidenceSource stays `Passive`.

| Directive | Must allow |
|-----------|------------|
| `script-src` | The cloud service's host, and `'unsafe-eval'` |
| `connect-src` | The cloud service's host |
| `worker-src` | `blob:` |

Some Device Detection Properties hold a script too, such as
`JavascriptHardwareProfile`. The client script runs these on the page, keeps
what they find in cookies whose names begin with `51D_`, and sends it back in a
second request where the JavaScript Builder has an endpoint.
`SetEnableCookies(false)` keeps it in session storage instead. These scripts
need `'unsafe-eval'` as well. Without it, a page gets its results and one
logged error where the `Promise` Property is `Full`, and no `fod` object where
it isn't.

Each sealed result is bound to the page that asked for it by a transaction. When
your server serves a page, it asks the Cloud Request Engine for a
`HumanConfidencePage`, which holds a new page id and a transaction the engine
keeps. The page loads the client script from the page's `ScriptURL`, which
carries the transaction, and sends the page's `ID` back beside its sealed result
as the `humanconfidencepage` parameter, the Evidence
`query.humanconfidencepage`. The engine redeems with the transaction it kept for
that page, and it can't be used again. A transaction is kept for 10 minutes, for
at most 10,000 pages, the oldest let go first, and your code never reads it. The
engine writes asterisks for a used one too, for 10 minutes more. A sealed
result with no transaction kept for its page isn't sent, and isn't redeemed. The
transactions are kept in the process that served the page, so the request with
the sealed result has to reach it. See the Human Confidence example in
`examples/pipeline/human_confidence`.

The Cloud Request Engine writes asterisks for the License Key, and for the
sealed result and the transaction of the request, in its log entries and in the
messages of its errors. The same goes for the entries the Pipeline writes about
an error of any Flow Element, the entries the Agent Signature Element writes
about a request, and the reason a Property has no value. The Evidence fields
`humanconfidence`, `transaction`, and `challenge` are read as these values, with
any prefix. The 51Did and Human Confidence clients write `(hidden)` for what a
call sent in the reason too. A Flow Element of your own can change the
Pipeline's entries in the same way, by implementing `core.ErrorLogTexter`. An
error of your own HTTP client is inside the engine's error as it was, for
`errors.As` to find. The engine never follows a redirect.

### Without a Pipeline

A server that doesn't process its requests through a Pipeline redeems a
sealed result with `did.HumanConfidenceClient`. Build one with
`did.NewHumanConfidenceClientBuilder` and the License Key, and call `Redeem`
with the sealed result the page sent and the transaction your server gave
that page, or an empty one where it gave none. Your server makes the
transaction, keeps it, and adds it to the client script's address as
`transaction`. `Redeem` makes one POST to the cloud service's `hc/redeem`,
with every input in the body, and gives a `HumanConfidenceRedeemResult`.
Its `Redemption` says what happened, with the same outcomes as a 51Did
redemption. Only `RedemptionSuccess` gives the Value the sealed result
holds, as `High`, `Medium` or `Low`, with HumanConfidenceSource `Passive` or
`Active`. Every other outcome gives `Medium` and no source. Where the cloud
service can't be reached, or answers with a status other than 200 or 503,
`Redeem` returns an error and a nil result, and reading HumanConfidence from that nil
result gives `Medium` with no source, so the visitor counts as `Medium`. The
client never follows a redirect, and writes `(hidden)` for the License Key, the
sealed result, and the transaction in the message of an error it returns.
`errors.As` finds the error of your own HTTP client in it as it was. See the
example in
`examples/pipeline/human_confidence_redeem`.

The engine follows the
[Human Confidence](https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md)
specification's draft.

## Thread safety

A Flow Data is used by one goroutine at a time, and is not safe to use from
several at once, apart from the members of a parallel group, which the
Pipeline runs itself. Once `Process` has returned, a Flow Data may pass to
another goroutine, which then uses it alone.

Using a Flow Data from another goroutine while `Process` runs is a data race.
It can end the whole program with a fatal error, such as
`fatal error: concurrent map read and map write`, which `recover` does not
catch, rather than return an error.

The Pipeline adds no lock for this, to keep processing fast for the usual case
of one goroutine per request. A caller that shares a Flow Data across
goroutines is responsible for any locking.

Element Data is written only by the Flow Element that provides it, or the Flow
Elements that share it, and only while they process. A late write, being a
write to the Flow Data once processing has finished, or to Element Data once
the Flow Elements that write it have finished, logs a warning to the
Pipeline's logger, once for each place in the code that makes it. Evidence
added late is ignored. Element Data, errors and values added late are kept,
apart from a value written to Element Data that a cache shares with other
requests, which is ignored. Element Data that embeds `core.WriteGuard` and
calls `CheckWrite`, such as the Derived Property Element's, refuses a late
write with a panic that wraps `core.ErrElementDataFinished`, because it holds
its values in a map with no lock that other goroutines may be reading. A
late write to the Translation Engine's Element Data, whose map takes a lock,
is kept with a warning. Adding Evidence, Element Data or an error to a Flow
Data once it is closed panics with `core.ErrFlowDataFinished`. Two Flow
Elements that write one Element Data instance must not be members of the
same parallel group, so two Derived Property Elements MUST NOT be members of
the same parallel group, nor two Translation Engines.

Once its Flow Element has finished, Element Data may be read from several
goroutines at once, except Element Data that reads its values from native
results, such as the Device Detection `DeviceData` and the IP Intelligence
`Data`. That Element Data takes no lock and is not safe to use from several
goroutines at once. Members of a parallel group after the Device Detection
or IP Intelligence on-premise Engine that read its Element Data are
responsible for thread-safe access to it. A `sync.Mutex` the readers share
protects it only when every reader takes it, and the Flow Elements in this
repository, such as the JSON Builder, the JavaScript Builder, the Set
Headers Element, the Derived Property Element, the Translation Engine and
the IP Intelligence Countries Translation Engine, take no lock when they
read other Element Data. So a member that reads that
Engine's Element Data must not share a parallel group with any of these
Flow Elements that also reads it, and the other members of the group that
read it must all take the same lock.

Where one of those Flow Elements is added to a parallel group with other
members, and an on-premise Engine is before the group or in it, `Build` runs
it just after the group and logs a warning. The group's data key then lists
the members left in it, and `FlowElements` lists the one moved after it. A
JSON Builder that is moved has the Element Data and errors of the whole group
in its JSON. `core.ReadsElementData` and `core.SingleReader` let your own Flow
Elements follow the same rule, and a Flow Element of yours that wraps one of
ours needs to declare the same method.

`FlowData.Close` returns the values of its Element Data to a pool, to be used
again by a later Flow Data. Call it once the Flow Data and its values are no
longer needed. Keeping a reference to Element Data after Close is not
supported, so copy the values you want to keep first. After Close, a read of
the Element Data, or of the Flow Data, returns an error that wraps
`core.ErrElementDataClosed`, and `AsMap` panics
with one. The on-premise Device Detection and IP Intelligence data return
their own `ErrDataFreed`. A reference kept after Close never reads another
request's values, even while another goroutine closes the Flow Data.

The web middleware does not close the Flow Data it makes, for a page or for
the JavaScript and JSON endpoints. When each request ends, it calls
`core.CloseResources`, which closes each Element Data that is an `io.Closer`
and that no cache shares, such as the on-premise Device Detection and IP
Intelligence data, so their native results are released at once. The Flow
Data and its other Element Data are left to the garbage collector and never
go back to a pool, so a value read from them after the request is the value
the request gave, whether a handler or a Flow Element kept them. After the
request, a value already read from native results is still given, and one
not read before can fail, so read the values that work outliving the request
needs while the request runs. Put
a time limit such as `http.TimeoutHandler` around the middleware, not inside
it, because the handler that a time limit gives up on keeps running after
the time limit has returned.

A custom Flow Element that gives the same Element Data to more than one Flow
Data, or keeps it across requests, marks it with `core.MarkShared`, so it never
goes back to a pool.

This follows the Pipeline specification's
[thread-safety page](https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/thread-safety.md).

## Package name and version

Each Flow Element in a 51Degrees package has the methods `PackageName` and
`PackageVersion`, which give the path of its Go module and the version of it
in use, such as `github.com/51Degrees/51degrees-go/pipeline/v4` and `v4.6.2`.
Both come from the build information Go puts in a program. The version is
`(devel)` where the module is built from its folder.

The methods are in the optional interface `core.PackageInfo`. Your own Flow
Elements build and run without it, and have no package name, even where they
embed a type from this module. To give yours a name and version, add the two
methods. `core.ElementPackage` reads both from any Flow Element.

Both methods can return what `core.ModulePath` and `core.ModuleVersion` give when
called with the Flow Element.

This follows the Pipeline specification's
[package name and version](https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/conceptual-overview.md#package-name-and-version).

## Design notes

This implementation follows a "hybrid" approach: public concepts and package
boundaries track the specification and the Java/.NET reference implementations,
while the internals are idiomatic Go. In particular:

- **Typed access via package-level generics.** Go interfaces cannot declare
  type-parameterized methods, so the strongly-typed accessors are functions
  (`core.Get[T]`, `core.GetFromElement[T]`, `typedmap.Get[T]`) layered over a
  non-generic interface, rather than generic methods.
- **Composition over inheritance.** The deep `FlowElement` → `AspectEngine` →
  `CloudAspectEngine` hierarchy of the reference implementations is flattened
  into small interfaces plus embeddable `Base*` structs. Caching is applied
  around an engine-supplied compute function passed to
  `BaseAspectEngine.Execute`, which runs it on the calling goroutine, following
  the strategy pattern recommended in the specification's
  [reference-implementation notes](https://github.com/51Degrees/specifications/blob/main/pipeline-specification/reference-implementation-notes.md).
  `SetLazyLoading` is deprecated and has no effect, as the specification's
  [lazy loading](https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/advanced-features/lazy-loading.md)
  page says. Long-running work belongs in a
  [lazy property](https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md#lazy-properties)
  of a Flow Element's own Element Data. The Cloud Request Engine works this
  way. It starts its HTTP request while it processes and returns without
  waiting, and every read of its `json-response` waits for that request.
  A request that fails is recorded as the Cloud Request Engine's error by the
  first Flow Element that reads `json-response` while the Flow Data is
  processed. Once processing has finished, the failure reaches only the
  reader, as the error of the read. Closing the engine, or the Pipeline that
  holds it, waits for every request the engine has started.

## Project documentation

For complete documentation on the Pipeline API and associated engines, see the
[51Degrees documentation site][Documentation].

[Documentation]: https://51degrees.com/documentation/index.html?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=readme.md&utm_term=project-documentation
