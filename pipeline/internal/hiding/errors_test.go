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

package hiding

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"
)

// libraryError is an error as an HTTP library gives.
type libraryError struct {
	Status   int
	Message  string
	Cause    error
	Response *http.Response
}

func (e *libraryError) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Message) }
func (e *libraryError) Unwrap() error { return e.Cause }

// An error with a License Key in its message is given another message, and is
// found as it was in the one given back.
func TestErrorHidesTheKeyInTheMessage(t *testing.T) {
	const key = "SECRET+KEY123"
	for _, v := range []Values{New(key), New().With(key)} {
		first := &libraryError{503, "sent " + key, &net.OpError{Op: "read", Net: "tcp",
			Err: syscall.ETIMEDOUT}, &http.Response{StatusCode: 503}}
		before := *first
		got := v.Error(first, mask)
		if got.Error() != "503: sent #" {
			t.Errorf("the message is %q", got)
		}
		var found *libraryError
		if !errors.As(got, &found) || found != first || *found != before ||
			errors.Unwrap(got) != error(first) {
			t.Errorf("the error found is %+v", found)
		}
		if !errors.Is(got, syscall.ETIMEDOUT) {
			t.Errorf("the outcome of %#v is lost", got)
		}
		failed, ok := got.(net.Error)
		if !ok || !failed.Timeout() || !failed.Temporary() {
			t.Errorf("%#v is not a timeout", got)
		}
	}
}

// listError is an error of a type that has no ==.
type listError []error

func (e listError) Error() string { return fmt.Sprint([]error(e)) }

// An error with none of the values in its message is given back itself, and so
// is nil.
func TestErrorGivesBackAnErrorWithoutTheKey(t *testing.T) {
	v := New("SECRET+KEY123").With("another")
	for _, err := range []error{nil, io.EOF, errors.New("no route"),
		&url.Error{Op: "Post", URL: "http://cloud.invalid", Err: io.EOF}} {
		if got := v.Error(err, mask); got != err {
			t.Errorf("%v is changed to %v", err, got)
		}
	}
	if got, ok := v.Error(listError{io.EOF}, mask).(listError); !ok || got[0] != io.EOF {
		t.Errorf("the error is %#v", got)
	}
}
