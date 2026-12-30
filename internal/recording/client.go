// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/authority"
)

const (
	// answerWithin bounds a question to the recorder, and stateWithin the one that tells
	// whether it is stuck: it then holds back large answers on some Gateways.
	answerWithin = 2 * time.Second
	stateWithin  = time.Second
	// identityLife is how long the panel uses a certificate it made for itself, and
	// identityRetry how soon after a failure it makes another: the authority may have
	// been replaced.
	identityLife  = time.Hour
	identityRetry = 5 * time.Second
	// maxAnswer bounds what is read of an answer.
	maxAnswer = 64 << 20
)

// Client asks the recorder. It proves with a certificate of the internal authority that
// it is the panel, and believes only a recorder with one.
type Client struct {
	// Address is the host and port of the recorder, and ServerName the name in its
	// certificate.
	Address, ServerName string
	// Authority reads the internal authority, which the panel alone can read.
	Authority func(context.Context) (authority.Pair, error)

	panel string
	mu    sync.Mutex
	http  *http.Client
	made  time.Time
}

// NewClient returns a client that has asked nothing yet.
func NewClient(address, serverName string, authority func(context.Context) (authority.Pair, error)) *Client {
	return &Client{Address: address, ServerName: serverName, Authority: authority, panel: rand.Text()}
}

func (c *Client) client(ctx context.Context) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http != nil && time.Since(c.made) < identityLife {
		return c.http, nil
	}
	pair, err := c.Authority(ctx)
	if err != nil {
		return nil, err
	}
	issuer, err := authority.Load(pair, time.Now())
	if err != nil {
		return nil, err
	}
	own, err := issuer.IssueClient(time.Now(), PanelName)
	if err != nil {
		return nil, err
	}
	identity, err := tls.X509KeyPair(own.Certificate, own.Key)
	if err != nil {
		return nil, fmt.Errorf("use the certificate of the panel: %w", err)
	}
	trusted := x509.NewCertPool()
	trusted.AppendCertsFromPEM(pair.Certificate)
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	c.http, c.made = &http.Client{Timeout: answerWithin, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, ServerName: c.ServerName, RootCAs: trusted, Certificates: []tls.Certificate{identity},
		},
		MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute,
	}}, time.Now()
	return c.http, nil
}

// again makes another certificate at the next question.
func (c *Client) again() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.made) > identityRetry {
		c.made = time.Time{}
	}
}

// errNotKept is an answer that there is no such recording, or call.
var errNotKept = errors.New("not kept")

func (c *Client) ask(ctx context.Context, method, path string, body, answer any) error {
	ask, err := c.client(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAway, err)
	}
	var sent io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, "https://"+c.Address+path, sent)
	if err != nil {
		return err
	}
	request.Header.Set(PanelHeader, c.panel)
	response, err := ask.Do(request)
	if err != nil {
		c.again()
		return fmt.Errorf("%w: %w", ErrAway, err)
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return errNotKept
	case http.StatusTooManyRequests:
		return ErrTooMany
	default:
		return fmt.Errorf("%w: it answered %d", ErrAway, response.StatusCode)
	}
	if answer == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(answer); err != nil {
		return fmt.Errorf("%w: %w", ErrAway, err)
	}
	return nil
}

func pathOf(uid types.UID, more string) string {
	return RecordingsPath + url.PathEscape(string(uid)) + more
}

func (c *Client) state(ctx context.Context) (State, error) {
	var s State
	ctx, cancel := context.WithTimeout(ctx, stateWithin)
	defer cancel()
	err := c.ask(ctx, http.MethodGet, StatePath, nil, &s)
	return s, err
}

// leave says that this replica of the panel stops. The state no longer counts it.
func (c *Client) leave(ctx context.Context) (State, error) {
	var s State
	err := c.ask(ctx, http.MethodPost, StatePath+"/leave", nil, &s)
	return s, err
}

// start asks to record. Until it is confirmed what was recorded before stays.
func (c *Client) start(ctx context.Context, uid types.UID, a Asked) error {
	return c.ask(ctx, http.MethodPut, pathOf(uid, ""), a, nil)
}

func (c *Client) confirm(ctx context.Context, uid types.UID) error {
	return c.ask(ctx, http.MethodPost, pathOf(uid, "/confirm"), nil, nil)
}

// abandon takes back a start that is not confirmed.
func (c *Client) abandon(ctx context.Context, uid types.UID) error {
	return c.ask(ctx, http.MethodPost, pathOf(uid, "/abandon"), nil, nil)
}

// end ends the recording with the number given, or with zero whichever there is.
func (c *Client) end(ctx context.Context, uid types.UID, number int64, why End) error {
	query := url.Values{"why": {string(why)}, "number": {strconv.FormatInt(number, 10)}}
	return c.ask(ctx, http.MethodPost, pathOf(uid, "/end")+"?"+query.Encode(), nil, nil)
}

func (c *Client) view(ctx context.Context, uid types.UID) (View, bool, error) {
	var v View
	err := c.ask(ctx, http.MethodGet, pathOf(uid, ""), nil, &v)
	if errors.Is(err, errNotKept) {
		return View{}, false, nil
	}
	return v, err == nil, err
}

func (c *Client) call(ctx context.Context, uid types.UID, id int64) (Call, bool, error) {
	var call Call
	err := c.ask(ctx, http.MethodGet, pathOf(uid, "/calls/"+strconv.FormatInt(id, 10)), nil, &call)
	if errors.Is(err, errNotKept) {
		return Call{}, false, nil
	}
	return call, err == nil, err
}
