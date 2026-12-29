// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package client

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"bof/service/stash/daemon"
	"bof/service/stash/store"
)

type Error string

func (e Error) Error() string { return string(e) }

type Client struct {
	Socket  string
	Timeout time.Duration
}

func New(socket string) *Client {
	return &Client{Socket: socket, Timeout: 5 * time.Second}
}

func (c *Client) call(method string, req, resp any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := net.DialTimeout("unix", c.Socket, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(conn, "API %s %d\n%s", method, len(body), body); err != nil {
		return err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return err
	}
	line = strings.TrimSpace(line)
	if code, ok := strings.CutPrefix(line, "ERR "); ok {
		return Error(code)
	}
	nStr, ok := strings.CutPrefix(line, "OK ")
	if !ok {
		return fmt.Errorf("stash.svc: bad reply %q", line)
	}
	n, err := strconv.Atoi(nStr)
	if err != nil || n < 0 || n > 16<<20 {
		return fmt.Errorf("stash.svc: bad length %q", line)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	if resp == nil {
		return nil
	}
	return json.Unmarshal(buf, resp)
}

func (c *Client) Ping() error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	conn, err := net.DialTimeout("unix", c.Socket, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte("PING\n")); err != nil {
		return err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.HasPrefix(line, "OK") {
		return fmt.Errorf("stash.svc: %s", strings.TrimSpace(line))
	}
	return nil
}

func (c *Client) Get(root, name string) (store.Item, bool, error) {
	var resp daemon.GetResponse
	if err := c.call("Get", daemon.GetRequest{Root: root, Name: name}, &resp); err != nil {
		return store.Item{}, false, err
	}
	return resp.Item, resp.Found, nil
}

func (c *Client) Put(root, name string, value []byte, ttlSec int64, ifUpdated *int64) (store.Item, error) {
	var resp daemon.PutResponse
	req := daemon.PutRequest{
		Root: root, Name: name, Value: value, TTLSec: ttlSec, IfUpdated: ifUpdated,
	}
	if err := c.call("Put", req, &resp); err != nil {
		return store.Item{}, err
	}
	return resp.Item, nil
}

func (c *Client) Delete(root, name string) (bool, error) {
	var resp daemon.DeleteResponse
	if err := c.call("Delete", daemon.DeleteRequest{Root: root, Name: name}, &resp); err != nil {
		return false, err
	}
	return resp.Deleted, nil
}

func (c *Client) List(root, prefix, cursor string, limit int, includeValue bool) ([]store.Item, string, error) {
	var resp daemon.ListResponse
	req := daemon.ListRequest{
		Root: root, Prefix: prefix, Cursor: cursor, Limit: limit, IncludeValue: includeValue,
	}
	if err := c.call("List", req, &resp); err != nil {
		return nil, "", err
	}
	return resp.Items, resp.NextCursor, nil
}

func (c *Client) ListRoots(prefix, cursor string, limit int) ([]store.RootInfo, string, error) {
	var resp daemon.ListRootsResponse
	req := daemon.ListRootsRequest{
		Prefix: prefix, Cursor: cursor, Limit: limit,
	}
	if err := c.call("ListRoots", req, &resp); err != nil {
		return nil, "", err
	}
	return resp.Roots, resp.NextCursor, nil
}

func (c *Client) Purge(root string) (int64, error) {
	var resp daemon.PurgeResponse
	if err := c.call("Purge", daemon.PurgeRequest{Root: root}, &resp); err != nil {
		return 0, err
	}
	return resp.Removed, nil
}
