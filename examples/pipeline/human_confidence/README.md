# Human Confidence example

Human Confidence says how likely it is that a person is looking at a web
page. The program in this folder is a small web server and one page that
show it working, the way a publisher's website would use it. It's a web
demo rather than a console program, because the browser tests only run in a
browser. It uses the Pipeline API's Cloud Request Engine and Human Confidence
Engine.

## The flow

The page shows three rows, one for each step. Each row shows the two
Properties `HumanConfidenceSource` and `HumanConfidence`, or the reason the
Pipeline gives where one has no value. The second row shows them as the
client script gives them, and the page sends the sealed result to the
server whatever its source.

1. **Passive.** The server processes the visitor's request headers (only
   those the cloud lists in its `evidencekeys`) and IP address through its
   Pipeline, and reads the two Properties.
2. **Active.** The server gives each page it serves an id and a
   transaction, which the Cloud Request Engine issues and keeps
   (`HumanConfidencePage`). The page loads the 51Degrees client script from
   the page's script address, which carries the transaction. When the script
   completes, `HumanConfidenceSource` is `Active` and `HumanConfidence`
   holds a sealed result. The browser can't read it or change it.
3. **Read with the sealed result.** The page sends the sealed result back to
   the server as `humanconfidence`, with its page id as
   `humanconfidencepage`, which the server adds as the Evidence
   `query.humanconfidence` and `query.humanconfidencepage`, and the server
   reads the two Properties again. The Cloud Request Engine redeems the
   sealed result in the request it already makes, with the account's
   License Key and the transaction it kept for the page, so the server never
   redeems anything itself. `HumanConfidenceSource` is the source the cloud
   gives, `Active` here, and `HumanConfidence` is the redeemed Value. A
   sealed result redeems once, within ten seconds. Where it can't be
   redeemed, for any reason, `HumanConfidence` is `Medium` and
   `HumanConfidenceSource` has no value, with a message that says why. The
   page then offers to send the same sealed result again, which gives
   `Medium`, because the page's transaction has been used.

The transaction is kept in the server process that served the page, so the
request with the sealed result has to reach that process.

The client script reports complete only after the browser tests have run
and one more request has answered, so the second row fills a few seconds
after the first. A page can read the first answer's Properties sooner
through the client script's change handlers.

Where a page sets a Content Security Policy, it must allow these for the
browser tests to run. Otherwise `HumanConfidenceSource` stays `Passive`.

| Directive | Must allow |
| --- | --- |
| `script-src` | The cloud's host, and `'unsafe-eval'` |
| `connect-src` | The cloud's host |
| `worker-src` | `blob:` |

## What you need

- **A Resource Key** with the properties `HumanConfidence` and
  `HumanConfidenceSource`. When the key lacks `HumanConfidence`, the server
  and the page say so, with a link to
  [contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=what-you-need).
- **Leave the Resource Key's domain list empty,** or include `localhost`
  and the server's own address. The server calls the cloud with the same
  key, and a call from a server has no `Origin` header.
- **A License Key** of the same account. The server's Cloud Request Engine uses it to redeem. It
  never goes in the page.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `_51DEGREES_RESOURCE_KEY` | The Resource Key. Required. With none, the program says where to create one and ends without an error. |
| `_51DEGREES_LICENSE_KEY` | A License Key of the same account. Server side only. Needed to redeem. |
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

The tests whose names start `TestLive` make a passive call like the
example's against the staging cloud, because the production cloud doesn't
serve `HumanConfidenceSource` yet. `CLOUD_STAGING_ENDPOINT` names the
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

1. The first row shows `Passive` and a level.
2. After a few seconds, the second row shows the source the client script
   gives, `Active` where the Resource Key includes `HumanConfidenceSource`,
   and a sealed result.
3. The third row shows `Active` and the redeemed Value.
4. **Send the same sealed result again** shows that no transaction is kept
   for the page, and `Medium`.

Results vary by browser and device. A sealed result sent more than ten
seconds after the tests gives `Medium`, and says it expired. Without a
License Key, the third row shows `Medium`, and says so.

If the second row never fills, the browser tests didn't finish. A browser
driven by a test needs the location prompt answered, as a visitor would
answer it. If it shows no HumanConfidence, there is nothing to send, and
the Resource Key may not include `HumanConfidence`.

## What a run costs

Every call to the cloud is one use against the subscription behind the
keys. A page load makes several, being the server's passive call, the
client script's calls, and the server's call with the sealed result.

## Find out more

- [Documentation](https://51degrees.com/documentation/?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
- [Pricing](https://51degrees.com/pricing?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
- [Contact us](https://51degrees.com/contact-us?utm_source=github&utm_medium=readme&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more)
