// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bof-site/cbbs"
	"bof-site/service/ipc/daemon"
	"bof/lib/svcctl"
)

func main() { svcctl.Exit(run()) }

func run() int {
	bbsHome := os.Getenv("BBSHOME")
	if bbsHome == "" {
		bbsHome = bbs.BBSHome()
	}

	defaultSocket := filepath.Join(bbsHome, "run", "ipc.svc.sock")
	sockPath := flag.String("socket", defaultSocket, "Path to ipc.svc UNIX domain socket")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		printUsage()
		return 1
	}

	var err error
	cmd := args[0]
	switch cmd {
	case "restart":
		return svcctl.Main(svcctl.Options{Name: "ipc.svc", Socket: *sockPath, Ping: ping}, args[1:])
	case "ping":
		err = doPing(*sockPath)
	case "chatmsg":
		if len(args) < 3 {
			fmt.Fprintf(os.Stderr, "Usage: ipc.ctl chatmsg <to_userid> <message>\n")
			return 1
		}
		err = doChatMsg(*sockPath, args[1], args[2])
	case "talk":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Usage: ipc.ctl talk <to_userid> [sig]\n")
			return 1
		}
		sig := 3
		if len(args) >= 3 {
			if s, err := strconv.Atoi(args[2]); err == nil {
				sig = s
			}
		}
		err = doTalk(*sockPath, args[1], sig)
	case "live-pub":
		if len(args) < 3 {
			fmt.Fprintf(os.Stderr, "Usage: ipc.ctl live-pub <board:file|bid:aid> <comment> OR ipc.ctl live-pub <board|bid> <file|aid> <comment>\n")
			return 1
		}
		var bid uint32
		var aid uint64
		var comment string
		if len(args) >= 4 {
			bid, aid, err = resolveBidAndAid(args[1], args[2])
			comment = args[3]
		} else {
			bid, aid, err = parseTarget(args[1])
			comment = args[2]
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		err = doLivePub(*sockPath, bid, aid, comment)
	case "live-sub":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Usage: ipc.ctl live-sub <board:file|bid:aid> OR ipc.ctl live-sub <board|bid> <file|aid>\n")
			return 1
		}
		var bid uint32
		var aid uint64
		if len(args) >= 3 {
			bid, aid, err = resolveBidAndAid(args[1], args[2])
		} else {
			bid, aid, err = parseTarget(args[1])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		err = doLiveSub(*sockPath, bid, aid)
	case "conns", "connections", "clients":
		err = doConns(*sockPath)
	case "status":
		err = doStatus(*sockPath)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		printUsage()
		return 1
	}
	if err != nil {
		// do* errors carry the complete message.
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func printUsage() {
	fmt.Printf("PTT BBS IPC Control Utility (ipc.ctl)\n\n")
	fmt.Printf("Usage: ipc.ctl [options] <command> [arguments]\n\n")
	fmt.Printf("Commands:\n")
	fmt.Printf("  ping                        Check connectivity to ipc.svc\n")
	fmt.Printf("  chatmsg <to_userid> <msg>   Send a test chat message\n")
	fmt.Printf("  talk <to_userid> [sig]      Send a test talk/page request (sig: 3=Gomoku, 4=CHC)\n")
	fmt.Printf("  live-pub <topic> <comment>  Publish a live comment to a topic\n")
	fmt.Printf("  live-sub <topic>            Subscribe and stream live comments for a topic\n")
	fmt.Printf("  conns                       Query active connections count\n")
	fmt.Printf("  status                      Query service status and active connections\n")
	fmt.Printf("  %s\n\n", svcctl.Usage)
	fmt.Printf("Options:\n")
	fmt.Printf("  -socket <path>              UNIX socket path (default: $BBSHOME/run/ipc.svc.sock)\n")
}

func connect(sockPath string) (net.Conn, error) {
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("Error: cannot connect to ipc.svc at %s: %w", sockPath, err)
	}
	return conn, nil
}

func doPing(sockPath string) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	hdr := &daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypePing,
		Seq:     1,
		Len:     0,
	}
	if _, err := conn.Write(hdr.Encode()); err != nil {
		return fmt.Errorf("Write error: %w", err)
	}

	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Read error: %w", err)
	}

	if respHdr.Type == daemon.IPCTypePong {
		fmt.Println("PONG (ipc.svc is alive and healthy)")
	} else {
		fmt.Printf("Received unexpected response type: 0x%04x\n", respHdr.Type)
	}
	return nil
}

// ping sends an IPC ping and expects a pong.
func ping(sockPath string) error {
	conn, err := svcctl.Dial(sockPath, svcctl.PingTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	hdr := &daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypePing,
		Seq:     1,
	}
	if _, err := conn.Write(hdr.Encode()); err != nil {
		return err
	}
	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return err
	}
	if respHdr.Type != daemon.IPCTypePong {
		return fmt.Errorf("unexpected response type 0x%04x", respHdr.Type)
	}
	return nil
}

func doChatMsg(sockPath string, toUser, msg string) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	// 1. Register as ctl
	reg := &daemon.RegisterPayload{PID: uint32(os.Getpid()), USlot: 0}
	copy(reg.UserID[:], "SYSOP_CTL")
	regPkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeRegister,
		Seq:     1,
		Len:     uint32(len(reg.Encode())),
	}).Encode(), reg.Encode()...)
	if _, err := conn.Write(regPkt); err != nil {
		return fmt.Errorf("Register error: %w", err)
	}
	ackHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Register ACK read error: %w", err)
	}
	ackBuf := make([]byte, ackHdr.Len)
	_, _ = io.ReadFull(conn, ackBuf)

	// 2. Send CHATMSG
	chatmsg := &daemon.ChatMsgPayload{
		FromPID:   uint32(os.Getpid()),
		FromUSlot: 0,
		MsgMode:   0,
		Timestamp: uint32(time.Now().Unix()),
	}
	copy(chatmsg.FromUserID[:], "SYSOP_CTL")
	copy(chatmsg.ToUserID[:], toUser)
	copy(chatmsg.Text[:], msg)

	chatMsgEncoded := chatmsg.Encode()
	chatMsgPkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeChatMsgSend,
		Seq:     2,
		Len:     uint32(len(chatMsgEncoded)),
	}).Encode(), chatMsgEncoded...)

	if _, err := conn.Write(chatMsgPkt); err != nil {
		return fmt.Errorf("Send chatmsg error: %w", err)
	}

	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Read response error: %w", err)
	}

	payload := make([]byte, respHdr.Len)
	_, _ = io.ReadFull(conn, payload)
	ack, _ := daemon.DecodeAckPayload(payload)
	if ack.Code == 0 {
		fmt.Printf("Success: chatmsg sent to %s: \"%s\"\n", toUser, msg)
	} else {
		fmt.Printf("Failed: Code=%d, Message=%s\n", ack.Code, ack.MessageString())
	}
	return nil
}

func doTalk(sockPath string, toUser string, sig int) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	// 1. Register as ctl
	reg := &daemon.RegisterPayload{PID: uint32(os.Getpid()), USlot: 0}
	copy(reg.UserID[:], "SYSOP_CTL")
	regPkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeRegister,
		Seq:     1,
		Len:     uint32(len(reg.Encode())),
	}).Encode(), reg.Encode()...)
	if _, err := conn.Write(regPkt); err != nil {
		return fmt.Errorf("Register error: %w", err)
	}
	ackHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Register ACK read error: %w", err)
	}
	ackBuf := make([]byte, ackHdr.Len)
	_, _ = io.ReadFull(conn, ackBuf)

	// 2. Send TALK
	talk := &daemon.TalkPayload{
		FromPID:   uint32(os.Getpid()),
		FromUSlot: 0,
		Sig:       int32(sig),
		IsUrgent:  0,
	}
	copy(talk.FromUserID[:], "SYSOP_CTL")
	copy(talk.ToUserID[:], toUser)

	talkEncoded := talk.Encode()
	talkPkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeTalkReq,
		Seq:     2,
		Len:     uint32(len(talkEncoded)),
	}).Encode(), talkEncoded...)

	if _, err := conn.Write(talkPkt); err != nil {
		return fmt.Errorf("Send talk error: %w", err)
	}

	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Read response error: %w", err)
	}

	payload := make([]byte, respHdr.Len)
	_, _ = io.ReadFull(conn, payload)
	ack, _ := daemon.DecodeAckPayload(payload)
	if ack.Code == 0 {
		fmt.Printf("Success: Talk request (sig=%d) sent to %s\n", sig, toUser)
	} else {
		fmt.Printf("Failed: Code=%d, Message=%s\n", ack.Code, ack.MessageString())
	}
	return nil
}

func parseTarget(targetStr string) (uint32, uint64, error) {
	target := strings.TrimPrefix(targetStr, "live:")
	parts := strings.Split(target, ":")
	if len(parts) == 2 {
		return resolveBidAndAid(parts[0], parts[1])
	}
	return 0, 0, fmt.Errorf("invalid target format: %q (expected <board>:<filename> or <bid>:<aid>)", targetStr)
}

func resolveBidAndAid(boardStr, fileStr string) (uint32, uint64, error) {
	var bid uint32
	if b, err := strconv.ParseUint(boardStr, 10, 32); err == nil && b > 0 {
		bid = uint32(b)
	} else {
		shm, err := bbs.AttachSHM()
		if err == nil {
			if binfo, ok := shm.GetBoardByName(boardStr); ok {
				bid = uint32(binfo.BID)
			}
		}
	}
	if bid == 0 {
		return 0, 0, fmt.Errorf("unknown board or bid: %q", boardStr)
	}

	var aid uint64
	if strings.HasPrefix(fileStr, "M.") {
		aid = bbs.Fn2Aidu(fileStr)
	} else {
		a, err := strconv.ParseUint(fileStr, 0, 64)
		if err == nil {
			aid = a
		}
	}
	if aid == 0 {
		return 0, 0, fmt.Errorf("invalid post filename or aid: %q", fileStr)
	}
	return bid, aid, nil
}

func doLivePub(sockPath string, bid uint32, aid uint64, comment string) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	comment = strings.TrimRight(comment, "\r\n")

	ps := &daemon.PubSubPayload{
		Bid:       bid,
		Timestamp: uint32(time.Now().Unix()),
		Aid:       aid & daemon.AiduRawMask,
	}
	copy(ps.Text[:], comment)

	psEncoded := ps.Encode()
	pkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypePub,
		Seq:     1,
		Len:     uint32(len(psEncoded)),
	}).Encode(), psEncoded...)

	if _, err := conn.Write(pkt); err != nil {
		return fmt.Errorf("Publish error: %w", err)
	}

	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Read response error: %w", err)
	}
	payload := make([]byte, respHdr.Len)
	_, _ = io.ReadFull(conn, payload)
	ack, _ := daemon.DecodeAckPayload(payload)
	if ack.Code == 0 {
		fmt.Printf("Success: Live comment published to bid=%d aid=0x%016x: \"%s\"\n", bid, aid, comment)
	} else {
		fmt.Printf("Failed: Code=%d, Message=%s\n", ack.Code, ack.MessageString())
	}
	return nil
}

func doLiveSub(sockPath string, bid uint32, aid uint64) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	// 1. Register as subscriber
	reg := &daemon.RegisterPayload{PID: uint32(os.Getpid()), USlot: 0}
	copy(reg.UserID[:], fmt.Sprintf("SUB_%d", os.Getpid()))
	regPkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeRegister,
		Seq:     1,
		Len:     uint32(len(reg.Encode())),
	}).Encode(), reg.Encode()...)
	if _, err := conn.Write(regPkt); err != nil {
		return fmt.Errorf("Register error: %w", err)
	}
	ackHdr, _ := daemon.ReadHeader(conn)
	ackBuf := make([]byte, ackHdr.Len)
	_, _ = io.ReadFull(conn, ackBuf)

	// 2. Subscribe
	ps := &daemon.PubSubPayload{
		Bid: bid,
		Aid: aid & daemon.AiduRawMask,
	}
	psEncoded := ps.Encode()
	pkt := append((&daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeSub,
		Seq:     2,
		Len:     uint32(len(psEncoded)),
	}).Encode(), psEncoded...)

	if _, err := conn.Write(pkt); err != nil {
		return fmt.Errorf("Subscribe error: %w", err)
	}
	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return fmt.Errorf("Subscribe ACK error: %w", err)
	}
	subAckBuf := make([]byte, respHdr.Len)
	_, _ = io.ReadFull(conn, subAckBuf)

	fmt.Printf("Subscribed to live target: bid=%d aid=0x%016x. Streaming comments (Ctrl-C to stop)...\n", bid, aid)

	// 3. Stream loop
	for {
		hdr, err := daemon.ReadHeader(conn)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Connection closed: %v\n", err)
			return nil
		}
		payload := make([]byte, hdr.Len)
		if _, err := io.ReadFull(conn, payload); err != nil {
			fmt.Fprintf(os.Stderr, "Read payload error: %v\n", err)
			return nil
		}
		if hdr.Type == daemon.IPCTypeLiveComment {
			comment, err := daemon.DecodePubSubPayload(payload)
			if err == nil {
				fmt.Printf("[%s] (bid=%d aid=0x%016x) %s\n", time.Now().Format("15:04:05"), comment.Bid, comment.Aid, comment.TextString())
			}
		}
	}
}

func queryStats(conn net.Conn) (*daemon.StatsPayload, error) {
	hdr := &daemon.Header{
		Magic:   daemon.IPCMagic,
		Version: daemon.IPCVersion,
		Type:    daemon.IPCTypeStatsReq,
		Seq:     1,
		Len:     0,
	}
	if _, err := conn.Write(hdr.Encode()); err != nil {
		return nil, fmt.Errorf("write error: %w", err)
	}

	respHdr, err := daemon.ReadHeader(conn)
	if err != nil {
		return nil, fmt.Errorf("read header error: %w", err)
	}
	if respHdr.Type != daemon.IPCTypeStatsResp && respHdr.Type != daemon.IPCTypePong {
		return nil, fmt.Errorf("unexpected response type: 0x%04x", respHdr.Type)
	}

	if respHdr.Len == 0 {
		return &daemon.StatsPayload{}, nil
	}

	payload := make([]byte, respHdr.Len)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, fmt.Errorf("read payload error: %w", err)
	}

	return daemon.DecodeStatsPayload(payload)
}

func formatDuration(sec uint32) string {
	d := time.Duration(sec) * time.Second
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	hours := d / time.Hour
	d -= hours * time.Hour
	mins := d / time.Minute
	d -= mins * time.Minute
	s := d / time.Second

	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm %02ds", days, hours, mins, s)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, s)
	}
	return fmt.Sprintf("%02dm %02ds", mins, s)
}

func doConns(sockPath string) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	stats, err := queryStats(conn)
	if err != nil {
		return fmt.Errorf("Error querying stats: %w", err)
	}

	fmt.Printf("Active connections: %d (registered sessions: %d, unique users: %d)\n",
		stats.ActiveClients, stats.ActiveSessions, stats.RegisteredUsers)
	return nil
}

func doStatus(sockPath string) error {
	conn, err := connect(sockPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	stats, err := queryStats(conn)
	if err != nil {
		return fmt.Errorf("Failed to query stats from service: %w", err)
	}

	xchatSock := filepath.Join(filepath.Dir(sockPath), "xchat.ipc.sock")
	chessSock := filepath.Join(filepath.Dir(sockPath), "chess.ipc.sock")
	fmt.Printf("ipc.svc is running on %s (Protocol v%d, Magic: 'IPCV' 0x%08x)\n",
		sockPath, daemon.IPCVersion, daemon.IPCMagic)
	fmt.Printf("  Uptime:                %s\n", formatDuration(stats.UptimeSec))
	fmt.Printf("  Active connections:    %d (registered sessions: %d, unique users: %d)\n",
		stats.ActiveClients, stats.ActiveSessions, stats.RegisteredUsers)
	fmt.Printf("  Active Live topics:    %d\n", stats.ActiveTopics)
	fmt.Printf("  Active chess games:    %d\n", stats.ActiveChess)
	fmt.Printf("  XChat bridge clients:  %d (backend: xchatd)\n", stats.ActiveXChat)
	fmt.Printf("  Total chat messages:   %d\n", stats.TotalChatMsg)
	fmt.Printf("  Total talk requests:   %d\n", stats.TotalTalk)
	fmt.Printf("  Total live comments:   %d\n", stats.TotalLive)
	fmt.Printf("xchat bridge is active on %s (backend: xchatd)\n", xchatSock)
	fmt.Printf("chess service is active on %s\n", chessSock)
	return nil
}
