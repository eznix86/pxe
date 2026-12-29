package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

var (
	headerTimeout = 30 * time.Second
	stallTimeout  = 30 * time.Second
)

var (
	errNoAnswer = errors.New("the server did not answer in time")
	errStalled  = errors.New("the server stopped sending")
)

type watched struct {
	body  io.ReadCloser
	ctx   context.Context
	stop  context.CancelCauseFunc
	timer *time.Timer
	quiet time.Duration
}

func (w *watched) Read(p []byte) (int, error) {
	w.timer.Reset(w.quiet)
	n, err := w.body.Read(p)
	w.timer.Stop()
	if err != nil && errors.Is(context.Cause(w.ctx), errStalled) {
		err = errStalled
	}
	return n, err
}

func (w *watched) Close() error {
	w.timer.Stop()
	err := w.body.Close()
	w.stop(nil)
	return err
}

func within(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx, stop := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(headerTimeout, func() { stop(errNoAnswer) })
	res, err := client.Do(req.WithContext(ctx))
	if answered := timer.Stop(); err != nil || !answered {
		if errors.Is(context.Cause(ctx), errNoAnswer) {
			err = fmt.Errorf("get %s: %w", req.URL, errNoAnswer)
		}
		if res != nil {
			_ = res.Body.Close()
		}
		stop(nil)
		return nil, err
	}
	quiet := stallTimeout
	timer = time.AfterFunc(quiet, func() { stop(errStalled) })
	timer.Stop()
	res.Body = &watched{body: res.Body, ctx: ctx, stop: stop, timer: timer, quiet: quiet}
	return res, nil
}
