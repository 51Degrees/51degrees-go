/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2026 51 Degrees Mobile Experts Limited, Davidson House,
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

package agentsignature

import (
	"context"
	"log/slog"
)

// guardedHandler passes each line on to the application's handler, and drops
// one that the handler panics on, so the handler ends neither a request nor
// the building of a Pipeline. Every line the Element writes goes through it.
type guardedHandler struct{ slog.Handler }

// guarded gives a logger that writes to the same place and never panics.
func guarded(logger *slog.Logger) *slog.Logger {
	return slog.New(guardedHandler{logger.Handler()})
}

func (g guardedHandler) Enabled(ctx context.Context, level slog.Level) (enabled bool) {
	defer func() { _ = recover() }()
	return g.Handler.Enabled(ctx, level)
}

func (g guardedHandler) Handle(ctx context.Context, record slog.Record) error {
	defer func() { _ = recover() }()
	return g.Handler.Handle(ctx, record)
}

func (g guardedHandler) WithAttrs(attrs []slog.Attr) (handler slog.Handler) {
	handler = g
	defer func() { _ = recover() }()
	return guardedHandler{g.Handler.WithAttrs(attrs)}
}

func (g guardedHandler) WithGroup(name string) (handler slog.Handler) {
	handler = g
	defer func() { _ = recover() }()
	return guardedHandler{g.Handler.WithGroup(name)}
}
