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

	"bof/service/notify/daemon"
	"bof/service/notify/store"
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
		return fmt.Errorf("notify.svc: bad reply %q", line)
	}
	n, err := strconv.Atoi(nStr)
	if err != nil || n < 0 || n > 16<<20 {
		return fmt.Errorf("notify.svc: bad length %q", line)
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
		return fmt.Errorf("notify.svc: %s", strings.TrimSpace(line))
	}
	return nil
}

func (c *Client) Add(n store.Notification) (store.Notification, bool, error) {
	var resp daemon.AddResponse
	err := c.call("Add", daemon.AddRequest{Notification: n}, &resp)
	return resp.Notification, resp.Created, err
}

func (c *Client) List(recipientID uint32, kind uint8, unreadOnly bool, offset, limit int) ([]store.Notification, error) {
	var resp daemon.ListResponse
	err := c.call("List", daemon.ListRequest{
		RecipientID: recipientID, Kind: kind, UnreadOnly: unreadOnly, Offset: offset, Limit: limit,
	}, &resp)
	return resp.Notifications, err
}

func (c *Client) UnreadCount(recipientID uint32) (replies, mentions int, err error) {
	var resp daemon.UnreadCountResponse
	err = c.call("UnreadCount", daemon.UnreadCountRequest{RecipientID: recipientID}, &resp)
	return resp.Replies, resp.Mentions, err
}

func (c *Client) MarkRead(recipientID uint32, id uint64, read bool) (store.Notification, error) {
	var resp daemon.MarkReadResponse
	err := c.call("MarkRead", daemon.MarkReadRequest{RecipientID: recipientID, ID: id, Read: read}, &resp)
	return resp.Notification, err
}

func (c *Client) MarkAllRead(recipientID uint32, kind uint8) (int, error) {
	var resp daemon.CountResponse
	err := c.call("MarkAllRead", daemon.MarkAllReadRequest{RecipientID: recipientID, Kind: kind}, &resp)
	return resp.Count, err
}

func (c *Client) MarkTargetDeleted(targetKind uint8, targetID uint64, deleted bool) (int, error) {
	var resp daemon.CountResponse
	err := c.call("MarkTargetDeleted", daemon.MarkTargetDeletedRequest{
		TargetKind: targetKind, TargetID: targetID, Deleted: deleted,
	}, &resp)
	return resp.Count, err
}

func (c *Client) Clear(recipientID uint32, kind uint8) (int, error) {
	var resp daemon.CountResponse
	err := c.call("Clear", daemon.MarkAllReadRequest{RecipientID: recipientID, Kind: kind}, &resp)
	return resp.Count, err
}

func (c *Client) PurgePerson(recipientID uint32) (int, error) {
	var resp daemon.CountResponse
	err := c.call("PurgePerson", daemon.PurgePersonRequest{RecipientID: recipientID}, &resp)
	return resp.Count, err
}
