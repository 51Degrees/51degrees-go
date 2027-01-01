# Human Confidence example

Human Confidence says how likely it is that a person is looking at a web
page. The program in this folder is a small web server and one page that
show it working, the way a publisher's website would use it. It's a web
demo rather than a console program, because the browser tests only run in a
browser.

## The flow

1. **The page.** The first request of a session gets a random transaction
   value, which the server keeps in the session. The page loads the
   51Degrees client script from
   `https://cloud.51degrees.com/api/v4/RESOURCE_KEY.js?transaction=VALUE`,
   with the Resource Key and that value. The page is sent with
   `Cache-Control: no-store`, so no cache gives one visitor's value to
   another.
2. **The sealed value.** The client script runs the browser tests. When it
   completes, the page holds Human Confidence only as a sealed value in
   `derived.humanconfidence`, which it can't read or change. The page posts
   that value to its own server at `/human-check` as `humanconfidence`.
3. **The redeem.** The server takes the session's transaction value out of
   the session, so it's used once. It posts it as `transaction`, with the
   sealed value as `sealedResult`, to
   `https://cloud.51degrees.com/api/v4/hc/redeem`, with the License Key in
   the `X-51D-License-Key` header. The answer is JSON. When its `status` is
   `success`, its `humanConfidence` is High, Medium or Low. Any other
   `status`, or no answer within 2 seconds, counts as Medium. A sealed value
   redeems within 10 seconds of being made, and only for the transaction
   it was made for.
4. **Acting on it.** The server acts on the answer, which in this demo is
   writing it to the console. Being a demo, the page also shows the answer
   the server got. Code you copy into a site keeps it on the server, for
   example to serve the page for High and a challenge for Medium.

The server passes nothing the visitor sends on to the cloud. Human
Confidence is judged on the JA4, HTTP/2 settings and IP address the cloud
measures on the browser's own connection when the client script calls it,
so a visitor can't supply them.

The demo keeps each session's transaction in memory, in the server process
that served the page, for at most 30 minutes, and only for session ids it
issued itself. A real site keeps the transaction in its own session store
instead, shared by all its servers, so the post with the sealed value can
reach any of them.

Where a page sets a Content Security Policy, it must allow these for the
browser tests to run. Otherwise `HumanConfidenceSource` stays `Passive`.

| Directive | Must allow |
| --- | --- |
| `script-src` | The cloud's host, and `'unsafe-eval'` |
| `connect-src` | The cloud's host |
| `worker-src` | `blob:` |

## What you need

- **A Resource Key** with the property `HumanConfidence`. When the key lacks
  it, the server and the page say so, with a link to
  [contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=what-you-need).
  They also show the message `HumanConfidence` has in place of a value, which
  says why it has none.
- **Leave the Resource Key's domain list empty,** or include `localhost`
  and the server's own address. The server checks the key's properties with
  the same key, and a call from a server has no `Origin` header.
- **A License Key** of the same account, valid for Human Confidence. The
  server uses it to redeem. It never goes in the page.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `_51DEGREES_RESOURCE_KEY` | The Resource Key. Required. With none, the program says where to create one and ends without an error. |
| `_51DEGREES_LICENSE_KEY` | A License Key of the same account. Server side only. Needed to redeem. Without one, every answer is Medium. |
| `_51DEGREES_CLOUD_ENDPOINT` | Optional. The API base including the `/api/v4/` segment. It defaults to `https://cloud.51degrees.com/api/v4/`. Set it to use another address. |
| `PORT` | The port to listen on. It defaults to `5151`. |

## How to run

From `examples/pipeline`, in PowerShell:

```
$env:_51DEGREES_RESOURCE_KEY = "your Resource Key"
$env:_51DEGREES_LICENSE_KEY = "your License Key"
go run ./human_confidence
```

Or in a bash shell:

```
export _51DEGREES_RESOURCE_KEY="your Resource Key"
export _51DEGREES_LICENSE_KEY="your License Key"
go run ./human_confidence
```

Then open `http://localhost:5151/` in a browser.

Apart from the live tests below, the tests use a fake cloud and need no keys.

```
go test ./human_confidence
```

The tests whose names start `TestLive` make a passive call against the
staging cloud, which CI sets for them. `CLOUD_STAGING_ENDPOINT` names the
staging cloud, with no default. With the key in
`RESOURCE_KEY_BESPOKE_STAGING` the answer has `HumanConfidenceSource` set
to `Passive` and a sealed `HumanConfidence`. A level is `High`, `Medium` or
`Low`, and `Unknown` is not one. With the key in
`_51DEGREES_RESOURCE_KEY_BASIC`, which is outside the Bespoke product, the
answer names `HumanConfidenceSource` as null, with a reason. Only CI sets
the two names without the `_51DEGREES_` prefix, in
`.github/workflows/cloud-human-confidence.yml`, and each test skips when a
name it needs isn't set. The active source comes back only to a
browser that has run the tests, so these tests don't check it.

## What you should see

1. After a few seconds, the first row shows that the page holds a sealed
   value, and its length. If the script hasn't completed after 10 seconds,
   the page posts an empty value, which the server counts as Medium.
2. The second row shows the level the server got from the redeem, and the
   third row the `status` the cloud gave, `success` when it was redeemed.
3. The server's console shows the same level and status.

Results vary by browser and device. Without a License Key, the second row
shows Medium and the third says why.

If the first row never fills, the browser tests didn't finish. A browser
driven by a test needs the location prompt answered, as a visitor would
answer it. If it says the value wasn't returned, the Resource Key may not
include `HumanConfidence`, and the server's answer is Medium.

## What a run costs

Every call to the cloud is one use against the subscription behind the
keys. A page load makes several, being the client script's calls and the
server's redeem. When the Resource Key lacks `HumanConfidence`, the server
makes one more at start, to read why it has no value.

## Find out more

- [Documentation](https://51degrees.com/documentation/?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
- [Pricing](https://51degrees.com/pricing?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
- [Contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
