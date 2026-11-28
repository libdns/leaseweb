# Leaseweb provider for libdns

[![Go Reference](https://pkg.go.dev/badge/github.com/libdns/leaseweb.svg)](https://pkg.go.dev/github.com/libdns/leaseweb)

Manage your Leaseweb DNS records with [libdns](https://github.com/libdns/libdns).
This version uses libdns v1.1.1 and requires Go 1.23 or newer.

## Getting started

Create an API key in the [Leaseweb customer portal](https://secure.leaseweb.com/)
under **Administration → API Key**. Pass it to the provider as `APIKey`.

Here's how to list the records for a domain:

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/libdns/leaseweb"
)

func main() {
	provider := leaseweb.Provider{APIKey: os.Getenv("LEASEWEB_API_KEY")}

	records, err := provider.GetRecords(context.Background(), "example.com.")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}

	for _, record := range records {
		rr := record.RR()
		fmt.Printf("%s %v %s %s\n", rr.Name, rr.TTL.Seconds(), rr.Type, rr.Data)
	}
}
```

Set `LEASEWEB_API_KEY` in the environment before running the example.

## A few things to know

- Use `sub` for `sub.example.com` and `@` for the domain itself. The provider
  converts those names to the format Leaseweb expects.
- Zones work with or without the trailing dot, so `example.com.` and
  `example.com` are both fine.
- A TTL of zero defaults to 60 seconds. Adding a value to an existing record set
  keeps that set's TTL.

`GetRecords` returns typed libdns records. Use `record.RR()` if you just need the
name, type, TTL, and value, as in the example above.

`AppendRecords` adds values and keeps what's already there. `SetRecords` replaces
all values for each name/type pair you pass in. `DeleteRecords` removes only the
matching values and leaves the others alone.

Changes across multiple record sets aren't atomic. If a later request fails,
earlier changes may already have been applied.

## HTTP requests

Requests time out after 30 seconds and don't follow redirects. Record-list
responses are limited to 10 MiB. API errors include the HTTP status, but leave
out the response body so it doesn't end up in your logs.

You can set `HTTPClient` before using the provider if you need a custom transport
or a shorter timeout. Redirects are still blocked, and the timeout can't exceed
30 seconds. A custom transport needs to respect the request's context.

## Building and testing

From this directory, run:

```sh
go build ./...
go test ./...
go vet ./...
```

If you'd rather use Docker, open a shell with Go available:

```sh
docker run --rm -it -v "$PWD":/go/src/leaseweb -w /go/src/leaseweb golang:1.23
```

Then run the same commands inside the container. The tests use mocked API
responses; they don't change live DNS records.

GitHub Actions runs the tests with race detection and `go vet` on every push and
pull request, using Go 1.23 and the latest stable Go release. No API key is needed.
