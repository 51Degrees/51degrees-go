# Environment variable names

Every environment variable that 51Degrees defines for customers starts `_51DEGREES_`. This page lists the ones the modules, examples, tests, and CI scripts of this repository read and set, and the names that only CI uses. Each name holds one thing, and no name is filled from another.

The test `TestEveryVariableHasA51DegreesName` in [`common/variable_names_test.go`](common/variable_names_test.go) fails when a tracked file reads or sets a variable that is not in these tables, other than a name that Go, Git, GitHub, PowerShell, or the operating system defines. A name only CI uses must also be in the test's `ciOnly` list. Add a name here in the same change that first reads it.

## Names you set

| Name | Holds | Read by |
| --- | --- | --- |
| `_51DEGREES_RESOURCE_KEY` | Your Resource Key for the 51Degrees cloud service | The cloud examples |
| `_51DEGREES_LICENSE_KEY` | Your License Key, for data file updates, for the Human Confidence cloud calls, or to redeem a sealed Human Confidence result | The on-premise examples that update a data file, the Human Confidence examples, the Human Confidence redeem example, which redeems with it, and the CI script that fetches the data files. The tests of those examples give them a made-up key, as they update from or call a local stand-in |
| `_51DEGREES_DD_PATH` | The path of a Device Detection data file, in place of the free Lite file | The Device Detection and mixed examples, and their tests |
| `_51DEGREES_IPI_PATH` | The path of an IP Intelligence data file, in place of the free Lite file | The IP Intelligence and mixed examples, the IP Intelligence tests, and the performance tests |
| `_51DEGREES_EVIDENCE_YAML` | The path of a YAML evidence file, in place of the free evidence file | The on-premise examples and their tests |
| `_51DEGREES_CLOUD_ENDPOINT` | The address of the cloud service, in place of the public one | The Cloud Request Engine, the 51Did client, and the Human Confidence client, when `SetEndpoint` is not used, and the Human Confidence examples. The tests of the Device Detection and IP Intelligence cloud examples set it to a stand-in for the service |
| `_51DEGREES_EXAMPLE_HTTP_PORTS` | The port a web example listens on, 5151 unless set. The first is used when there are several, separated by commas | The two Human Confidence gate examples, the Device Detection `web`, `uach`, `cloud/getting_started_web`, and `onpremise/getting_started_web` examples, the IP Intelligence `getting_started_web` and `getting_started_web_cloud` examples, and their tests |
| `_51DEGREES_JA4_HEADER` | The name of the request header that holds the visitor's JA4, set by your TLS terminator or load balancer | The Human Confidence JA4 gate example, and its tests |
| `_51DEGREES_H2_HEADER` | The name of the request header that holds the visitor's HTTP/2 settings, set by your TLS terminator or load balancer | The Human Confidence JA4 gate example, and its tests |
| `_51DEGREES_GA4_MEASUREMENT_ID` | Your GA4 measurement ID, `G-...`. With `_51DEGREES_GA4_API_SECRET` set too, the server sends the Human Confidence level to Google Analytics | The Human Confidence gate example, and its tests |
| `_51DEGREES_GA4_API_SECRET` | A Measurement Protocol API secret for that GA4 stream, which stays on the server | The Human Confidence gate example, and its tests |
| `_51DEGREES_GA4_ENDPOINT` | The address of GA4's Measurement Protocol collect endpoint, `https://www.google-analytics.com/mp/collect` unless set | The Human Confidence gate example, and its tests |

## Names that change how the C code builds

The Device Detection and IP Intelligence modules compile their C code with `-Wall -Wextra` on every `go build`, so a compiler warning is shown. A warning stops the build only when the name below asks for it. 51Degrees' own builds set it to `true`. Customers normally leave it unset, so that a newer compiler cannot stop an install.

| Name | Holds | Read by |
| --- | --- | --- |
| `_51DEGREES_WARNINGS_AS_ERRORS` | `true`, in any case, to make every C compiler warning an error. Unset, or any other value, leaves warnings as warnings | The CI scripts, through `ci/products.ps1`, which add `-Werror` to `CGO_CFLAGS` for the go commands they run, keeping the go command's default of `-g -O2` when `CGO_CFLAGS` is not set. The tests of the two C packages, which fail when it is `true` and `CGO_CFLAGS` has no `-Werror` |

## Names the tests read

The test of the IP Intelligence cloud example runs it with `_51DEGREES_RESOURCE_KEY` set to `_51DEGREES_RESOURCE_KEY_BESPOKE`, and requires the values that key gives for a known address. It is skipped when the key is not set. `.github/workflows/cloud-ip-intelligence.yml` sets the key and fails when the test is skipped. The test of the Device Detection cloud TAC lookup example runs it with `_51DEGREES_RESOURCE_KEY_BESPOKE`, and requires at least one device for each TAC. It is skipped when the key is not set. `.github/workflows/cloud-tac-lookup.yml` sets the key and fails when the test is skipped.

| Name | Holds |
| --- | --- |
| `_51DEGREES_RESOURCE_KEY_BASIC` | A Resource Key on the basic data tier |
| `_51DEGREES_RESOURCE_KEY_BESPOKE` | A Resource Key that includes every property |

The live Human Confidence class library tests in `pipeline/did/human_confidence_live_test.go` get a sealed result with `_51DEGREES_RESOURCE_KEY_BESPOKE` and redeem it with the name below. They skip when either name is not set.

| Name | Holds |
| --- | --- |
| `_51DEGREES_LICENSE_KEY_BESPOKE` | The License Key of the same account as `_51DEGREES_RESOURCE_KEY_BESPOKE`, which redeems its sealed results |

The live 51Did client tests in `pipeline/did/live_test.go` read the two names below and skip when the Resource Key is not set. `.github/workflows/cloud-51did.yml` sets them and fails when a test is skipped.

| Name | Holds |
| --- | --- |
| `_51DEGREES_RESOURCE_KEY_51DID` | A Resource Key with the FODid product |
| `_51DEGREES_LICENSE_KEY_51DID` | The License Key of the same account, which redeem needs |

The live Human Confidence tests read `_51DEGREES_RESOURCE_KEY_BASIC` as well, against the staging cloud, as the next section says.

## Names only CI uses

The live Human Confidence tests in `examples/pipeline/human_confidence/live_test.go` check `HumanConfidenceSource`, which the production cloud does not serve yet, and that a Resource Key call gets a sealed `HumanConfidence`, so they call the staging cloud. They read the two names below, with `_51DEGREES_RESOURCE_KEY_BASIC` for a key outside the Bespoke product, and skip when a name is not set. No customer sets these names, so they have no `_51DEGREES_` prefix. common-ci passes on only `_51DEGREES_` names, so only `.github/workflows/cloud-human-confidence.yml` sets them, and that workflow fails when a name is empty or a test is skipped. The tests move back to `_51DEGREES_CLOUD_ENDPOINT` once the production cloud serves these.

| Name | Holds | Kind |
| --- | --- | --- |
| `CLOUD_STAGING_ENDPOINT` | The staging cloud's API base, ending `/api/v4/` | An organization variable |
| `RESOURCE_KEY_BESPOKE_STAGING` | A Resource Key with the Bespoke product that the staging cloud knows | An organization secret |

## A name CI sets for the published-examples run

The `Examples vs Published Modules` workflow sets the name below from its `version` input, and `ci/run-published-examples.ps1` reads it to pin every published module. Only CI sets it, so it is listed here among the names only CI uses, but it keeps the `_51DEGREES_` prefix because its value is a published version. No test outside that run reads it.

| Name | Holds |
| --- | --- |
| `_51DEGREES_PACKAGE_VERSION` | Version of every published module, such as 4.6.2, or empty for the latest the Go proxy serves |

## Names a test sets for itself

| Name | Holds |
| --- | --- |
| `_51DEGREES_WEB_ETAG_CHILD` | Set by the ETag test for the child process it starts |
| `_51DEGREES_AGENT_SIGNATURE_LOGGER_CHILD` | Set by the agent signature test of a logger that panics, for the child process it starts |
