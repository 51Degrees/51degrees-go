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

package dataupdate

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// offeredProducts is the body of a 300 response that offers two products.
const offeredProducts = `{"AvailableUris": [
	"https://distributor.example/download?LicenseKeys=TESTKEY&Product=IPIV4Enterprise",
	"https://distributor.example/download?LicenseKeys=TESTKEY&product=V4TAC",
	7, "https://distributor.example/download", "https://distributor.example/download?Product="],
	"Error": "There are multiple products."}`

// productEngine is an Engine that names the product of its data file.
type productEngine struct {
	fakeEngine
	product string
	path    string
}

func (p *productEngine) DataFileProduct(path string) string {
	p.path = path
	return p.product
}

// productServer redirects the first request of a check, and each request it
// was redirected to, until it has done so the number of times given. Then it
// answers a request that names a product with the data, and any other with a
// 300 that has the body given.
type productServer struct {
	*httptest.Server
	redirects int
	status    int
	body      string
	// refuses answers a request that names a product with a 300 too.
	refuses bool

	mu       sync.Mutex
	requests []*http.Request
}

func newProductServer(t *testing.T, redirects, status int, body string) *productServer {
	s := &productServer{redirects: redirects, status: status, body: body}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *productServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r)
	asked := len(s.requests)
	s.mu.Unlock()
	switch {
	case asked <= s.redirects:
		w.Header().Set("Location", fmt.Sprintf("/%d?%s", asked, r.URL.RawQuery))
		w.WriteHeader(s.status)
	case r.URL.Query().Get("Product") != "" && !s.refuses:
		_, _ = w.Write([]byte("DATA"))
	default:
		w.Header().Set("Location", "/first-offered")
		w.WriteHeader(http.StatusMultipleChoices)
		_, _ = w.Write([]byte(s.body))
	}
}

// asked is each request the server had, in order.
func (s *productServer) asked() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*http.Request(nil), s.requests...)
}

// check makes one check for an update from the URL for an Engine.
func check(t *testing.T, client *http.Client, engine Refreshable, url string) (error, *syncBuffer, []Complete) {
	t.Helper()
	svc, out := loggedService(client)
	defer svc.Close()
	var reported []Complete
	if err := svc.Register(engine, "Eng", Config{
		Identifier: "a", DataUpdateURL: url, UseIfModifiedSince: true,
		PublishedDate: func() time.Time { return loadedDate },
		OnComplete:    func(c Complete) { reported = append(reported, c) },
	}); err != nil {
		t.Fatal(err)
	}
	err := svc.CheckForUpdate("a")
	return err, out, reported
}

// wantStatus checks that a check was reported once, with the status given.
func wantStatus(t *testing.T, reported []Complete, want Status) {
	t.Helper()
	if len(reported) != 1 || reported[0].Status != want {
		t.Errorf("the check was reported as %v, want %s once", reported, want)
	}
}

// A 300 response that offers the product of the Engine's data file is followed
// by a request for that product, to the address that answered. The request
// names the product last and is otherwise the same.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/data-updates.md#license-keys-with-several-products
func TestTheProductOfTheDataFileIsRequested(t *testing.T) {
	for _, product := range []string{"V4TAC", "v4tac"} {
		t.Run(product, func(t *testing.T) {
			srv := newProductServer(t, 0, 0, offeredProducts)
			engine := &productEngine{product: product}
			err, out, reported := check(t, nil, engine,
				srv.URL+"/?LicenseKeys=TESTKEY&product=&Download=True")
			if err != nil {
				t.Fatal(err)
			}
			wantStatus(t, reported, StatusSuccess)
			if engine.bytesCount() != 1 {
				t.Errorf("the Engine was refreshed %d times, want once", engine.bytesCount())
			}
			asked := srv.asked()
			if len(asked) != 2 {
				t.Fatalf("%d requests were made, want 2", len(asked))
			}
			if got, want := asked[1].URL.RequestURI(),
				"/?LicenseKeys=TESTKEY&Download=True&Product=V4TAC"; got != want {
				t.Errorf("the second request was for %s, want %s", got, want)
			}
			since := asked[0].Header.Get("If-Modified-Since")
			if since == "" || asked[1].Header.Get("If-Modified-Since") != since {
				t.Errorf("If-Modified-Since was %q and then %q, want the same date",
					since, asked[1].Header.Get("If-Modified-Since"))
			}
			first := srv.URL + "/?LicenseKeys=***TKEY&product=&Download=True"
			second := srv.URL + "/?LicenseKeys=***TKEY&Download=True&Product=V4TAC"
			rest := out.String()
			for _, want := range []string{
				line("INFO", "Checking for update from '"+first+"' for Engine 'Eng'"),
				line("INFO", "Requesting product 'V4TAC' from '"+first+"' for Engine 'Eng'"),
				line("INFO", "Checking for update from '"+second+"' for Engine 'Eng'"),
				line("INFO", "Downloaded new data from '"+second+"' for Engine 'Eng'"),
			} {
				_, after, found := strings.Cut(rest, want)
				if !found {
					t.Fatalf("missing, or out of order, %s in:\n%s", want, out)
				}
				rest = after
			}
		})
	}
}

// The Engine is given the location of its data file.
func TestTheProductIsReadForTheDataFile(t *testing.T) {
	srv := newProductServer(t, 0, 0, offeredProducts)
	engine := &productEngine{product: "V4TAC"}
	path := writeFile(t, "OLD")
	svc := New(nil, nil)
	defer svc.Close()
	if err := svc.Register(engine, "Eng", Config{DataFilePath: path, DataUpdateURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckForUpdate("Eng"); err != nil {
		t.Fatal(err)
	}
	if engine.path != path || engine.lastFile() != "DATA" {
		t.Errorf("the Engine was asked for the product of %q and loaded %q, want %q and DATA",
			engine.path, engine.lastFile(), path)
	}
}

// A 300 response that does not offer the product of the data file is an error
// that names the product and those offered.
func TestAProductThatIsNotOfferedIsAnError(t *testing.T) {
	for _, test := range []struct {
		name, product string
		engine        Refreshable
	}{
		{"another product", "V4Enterprise", &productEngine{product: "V4Enterprise"}},
		{"no product known", "", &productEngine{}},
		{"an Engine that names no product", "", &fakeEngine{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := newProductServer(t, 0, 0, offeredProducts)
			err, _, reported := check(t, nil, test.engine, srv.URL+"/?LicenseKeys=TESTKEY")
			want := "Product '" + test.product + "' is not offered by data update service at '" +
				srv.URL + "/?LicenseKeys=***TKEY' for engine 'Eng'. Products offered: 'IPIV4Enterprise,V4TAC'"
			if err == nil || err.Error() != want {
				t.Errorf("the error is %v, want %s", err, want)
			}
			wantStatus(t, reported, StatusHTTPSError)
			if asked := srv.asked(); len(asked) != 1 {
				t.Errorf("%d requests were made, want 1", len(asked))
			}
		})
	}
}

// Any other 300 response is the error of its status code.
func TestA300WithNoChoiceIsTheErrorOfItsStatusCode(t *testing.T) {
	for _, test := range []struct {
		name, query, body string
		refuses           bool
		requests          int
	}{
		{"a URL that names a product", "&PRODUCT=V4TAC", offeredProducts, true, 1},
		{"a second 300", "", offeredProducts, true, 2},
		{"no JSON", "", "choose one", false, 1},
		{"an empty list", "", `{"AvailableUris": []}`, false, 1},
		{"no product in the list", "", `{"AvailableUris": ["https://distributor.example/"]}`, false, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := newProductServer(t, 0, 0, test.body)
			srv.refuses = test.refuses
			err, _, reported := check(t, nil, &productEngine{product: "V4TAC"},
				srv.URL+"/?LicenseKeys=TESTKEY"+test.query)
			asked := srv.asked()
			if len(asked) != test.requests {
				t.Fatalf("%d requests were made, want %d", len(asked), test.requests)
			}
			want := "HTTP status code '300' from data update service at '" + srv.URL +
				strings.ReplaceAll(asked[len(asked)-1].URL.RequestURI(), "TESTKEY", "***TKEY") +
				"' for engine 'Eng'"
			if err == nil || err.Error() != want {
				t.Errorf("the error is %v, want %s", err, want)
			}
			wantStatus(t, reported, StatusHTTPSError)
		})
	}
}

// A check follows up to 20 redirects, and then asks the address that answered
// 300 for the product.
func TestACheckFollowsTwentyRedirects(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound,
		http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, redirects := range []int{11, 20} {
			t.Run(fmt.Sprintf("%d redirects of %d", redirects, status), func(t *testing.T) {
				srv := newProductServer(t, redirects, status, offeredProducts)
				err, out, reported := check(t, nil, &productEngine{product: "V4TAC"},
					srv.URL+"/?LicenseKeys=TESTKEY")
				if err != nil {
					t.Fatal(err)
				}
				wantStatus(t, reported, StatusSuccess)
				asked := srv.asked()
				if len(asked) != redirects+2 {
					t.Fatalf("%d requests were made, want %d", len(asked), redirects+2)
				}
				want := fmt.Sprintf("/%d?LicenseKeys=TESTKEY&Product=V4TAC", redirects)
				if got := asked[redirects+1].URL.RequestURI(); got != want {
					t.Errorf("the last request was for %s, want %s", got, want)
				}
				message := line("INFO", fmt.Sprintf("Requesting product 'V4TAC' from '%s/%d?LicenseKeys=***TKEY' "+
					"for Engine 'Eng'", srv.URL, redirects))
				if !strings.Contains(out.String(), message) {
					t.Errorf("missing %s in:\n%s", message, out)
				}
			})
		}
	}
	t.Run("one more", func(t *testing.T) {
		srv := newProductServer(t, 21, http.StatusFound, offeredProducts)
		err, _, reported := check(t, srv.Client(), &productEngine{product: "V4TAC"}, srv.URL)
		want := "HTTP status code '302' from data update service at '" + srv.URL + "' for engine 'Eng'"
		if err == nil || err.Error() != want {
			t.Errorf("the error is %v, want %s", err, want)
		}
		wantStatus(t, reported, StatusHTTPSError)
		if asked := srv.asked(); len(asked) != 21 {
			t.Errorf("%d requests were made, want 21", len(asked))
		}
	})
}

// A client that has its own CheckRedirect keeps it, and is left as it is.
func TestTheRedirectRuleOfAClientIsKept(t *testing.T) {
	srv := newProductServer(t, 3, http.StatusFound, offeredProducts)
	refused := errors.New("no more")
	client := &http.Client{CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) == 2 {
			return refused
		}
		return nil
	}}
	err, _, _ := check(t, client, &productEngine{product: "V4TAC"}, srv.URL)
	if !errors.Is(err, refused) || len(srv.asked()) != 2 {
		t.Errorf("the error is %v after %d requests, want the client's own after 2", err, len(srv.asked()))
	}
	plain := &http.Client{}
	if _, _, _ = check(t, plain, &fakeEngine{}, srv.URL); plain.CheckRedirect != nil {
		t.Error("the client given was changed")
	}
}
