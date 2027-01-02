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
package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// hidingElement fails, and leaves a value of its own out of what is logged.
type hidingElement struct{ *core.BaseElement }

func (hidingElement) Process(core.FlowData) error { return errors.New("failed") }

func (hidingElement) ErrorLogText(text string, _ core.FlowData) string {
	return strings.ReplaceAll(text, "PRIVATE", "*")
}

// panickingHandler panics with a text that holds the value.
type panickingHandler struct{ slog.Handler }

func (panickingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (panickingHandler) Handle(context.Context, slog.Record) error {
	panic("no room for PRIVATE")
}

// The entry for a panic met while the Pipeline runs is as the Pipeline's Flow
// Elements give it.
func TestAPanicIsLoggedAsTheElementsLetItBe(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(panickingHandler{})).
		SetSuppressProcessExceptions(true).
		AddFlowElement(hidingElement{core.NewBaseElement("hiding", nil, nil)}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(before)
	m := &Middleware{pipeline: p}
	if _, failed := m.process(httptest.NewRequest("GET", "/", nil)); !failed {
		t.Error("the panic was not reported as a failure")
	}
	if got := log.String(); !strings.Contains(got, "no room for *") || strings.Contains(got, "PRIVATE") {
		t.Errorf("the log is %q", got)
	}
}

// brokenElement panics when it's asked for the text of a log entry.
type brokenElement struct{ *core.BaseElement }

func (brokenElement) Process(core.FlowData) error { return errors.New("failed") }

func (brokenElement) ErrorLogText(string, core.FlowData) string { panic("broken") }

// An element that panics when it's asked for a text leaves it as it was, and
// the request carries on.
func TestAnElementThatPanicsOverATextLeavesIt(t *testing.T) {
	var log strings.Builder
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(slog.NewTextHandler(&log, nil))).
		SetSuppressProcessExceptions(true).
		AddFlowElement(brokenElement{core.NewBaseElement("broken", nil, nil)}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	m := &Middleware{pipeline: p}
	m.process(httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(log.String(), "error=failed") {
		t.Errorf("the log is %q", log.String())
	}
}
