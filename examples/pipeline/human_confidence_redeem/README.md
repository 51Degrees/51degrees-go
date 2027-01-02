# Human Confidence gate example

Human Confidence says how likely it is that a person is looking at a web
page. The program in this folder is a small web server that puts a gate in
front of one page, the way a website gates a product page, an article or a
form. It redeems the sealed result with the Human Confidence client,
`did.HumanConfidenceClient`, and needs no Pipeline. The
[Human Confidence example](../human_confidence) shows the same Properties
through the Pipeline API instead.

## The flow

1. The first time a session asks for the page, the server makes a random
   transaction and keeps it in the session. It sends a holding page with
   `Cache-Control: no-store`, which loads the 51Degrees client script from
   `https://cloud.51degrees.com/api/v4/RESOURCE_KEY.js?transaction=VALUE`.
2. When the script completes, the holding page posts
   `derived.humanconfidence` to `/human-check` as `humanconfidence` and
   reloads. That value is a sealed result, so the browser can't read it. If
   the script hasn't completed after 10 seconds, the page posts an empty
   value.
3. The server takes the transaction out of the session and calls
   `Redeem` on its `did.HumanConfidenceClient` with the sealed result and
   the transaction. The client holds the License Key, which never leaves
   the server. Only a redemption whose outcome is success gives
   `HumanConfidence` as High, Medium or Low, with `HumanConfidenceSource`.
   Every other outcome counts as Medium, with no source.
4. The server keeps the Value in the session for 30 minutes and acts on
   it. High gets the page, Medium goes to `/challenge` and Low goes to
   `/automated-access`. Replace those two pages with your own. The demo
   shows the Value the server acted on, and code you copy keeps it on the
   server.

The server never sends an empty value, a value larger than 16384 bytes, or
a value from a session with no transaction to the cloud, and counts each as
Medium. When the cloud can't be reached, or takes more than 2 seconds, the
Value is Medium with no source.

Where a page sets a Content Security Policy, it must allow these for the
browser tests to run. Otherwise `HumanConfidenceSource` stays `Passive`.

| Directive | Must allow |
| --- | --- |
| `script-src` | The cloud's host, and `'unsafe-eval'` |
| `connect-src` | The cloud's host |
| `worker-src` | `blob:` |

## The server code you write

```go
client, err := did.NewHumanConfidenceClientBuilder().
	SetLicenseKey(licenseKey).
	SetTimeout(2 * time.Second).
	Build()

// In the handler the page posts to, with the transaction the page was
// given. On an error the result is nil, and gives Medium.
result, err := client.Redeem(r.Context(),
	r.PostFormValue("humanconfidence"), transaction)
value := result.HumanConfidence()
```

## What you need

- **A Resource Key** with the property `HumanConfidence`. The key is in
  the holding page where anyone can read it, so limit it to your own
  domains. At start the server asks the cloud's `accessibleproperties`,
  with a plain HTTP request, whether the key carries `HumanConfidence`.
  When it doesn't, the server and the page say so, with a link to
  [contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=what-you-need).
- **A License Key** of the same account. It redeems the sealed result and
  stays on the server. Without one nothing is redeemed, and every visitor
  counts as Medium.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `_51DEGREES_RESOURCE_KEY` | The Resource Key. Required, and it has to carry `HumanConfidence`. With none, the program says where to create one and ends without an error. |
| `_51DEGREES_LICENSE_KEY` | A License Key of the same account. Server side only. Needed to redeem. |
| `_51DEGREES_CLOUD_ENDPOINT` | Optional. The API base including the `/api/v4/` segment. It defaults to `https://cloud.51degrees.com/api/v4/`. |

The server listens on port 5151.

## How to run

From `examples/pipeline`, in PowerShell:

```
$env:_51DEGREES_RESOURCE_KEY = "your Resource Key"
$env:_51DEGREES_LICENSE_KEY = "your License Key"
go run ./human_confidence_redeem
```

Or in a bash shell:

```
export _51DEGREES_RESOURCE_KEY="your Resource Key"
export _51DEGREES_LICENSE_KEY="your License Key"
go run ./human_confidence_redeem
```

Then open `http://localhost:5151/` in a browser.

The tests use a fake cloud and need no keys.

```
go test ./human_confidence_redeem
```

## What you should see

The holding page shows for a moment and reloads. In a current browser the
server then sends the protected page, saying it redeemed High, or sends you
to the challenge page for Medium or to the automated access page for Low.
Each page says the Value and source the server acted on. Reloading within
30 minutes gives the same result without asking the cloud again.

## Running more than one server

The session, and the transaction in it, are kept in the memory of the
server that served the holding page. Behind a load balancer, use a shared
session store or sticky sessions, or the sealed result can't be redeemed
and the visitor counts as Medium.

## What a run costs

Every call to the cloud is one use against the subscription behind the
keys. A first visit makes several, being the client script and each request
it makes from the browser, and the redeem call from the server. The check
of the key at start is one more, made once.

## Find out more

- [Documentation](https://51degrees.com/documentation/?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more)
- [Pricing](https://51degrees.com/pricing?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more)
- [Contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more)
