package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSavedCorePattern(t *testing.T) {
	cases := []struct {
		name string
		live string
		want string
	}{
		{name: "normal stock value", live: "|/usr/bin/stackdump\n", want: "|/usr/bin/stackdump"},
		{name: "kernel default", live: "core\n", want: "core"},
		{name: "empty", live: "", want: ""},
		{name: "blank", live: " \n", want: ""},
		// Leftover sentinel from an abnormal exit must not be recorded as the original,
		// otherwise restoring it would disable core dumps for the rest of the boot.
		{name: "our sentinel falls back to kernel default", live: "|/bin/true\n", want: "core"},
	}
	for _, tc := range cases {
		if got := savedCorePattern(tc.live); got != tc.want {
			t.Errorf("%s: savedCorePattern(%q) = %q, want %q", tc.name, tc.live, got, tc.want)
		}
	}
}

func TestServiceAllowlistAndCorePatternSanitize(t *testing.T) {
	if !isAllowedKindleService("kppmainapp") || !isAllowedKindleService("stackdumpd") {
		t.Fatalf("expected valid kindle services to be allowed")
	}
	for _, bad := range []string{"", "foo; rm -rf /", "$(id)", "kppmainapp\nreboot", "../evil"} {
		if isAllowedKindleService(bad) {
			t.Errorf("expected malicious service %q to be rejected", bad)
		}
	}
	if sanitizeCorePattern("core\n|/bin/sh") != "" || sanitizeCorePattern("a\x00b") != "" {
		t.Fatalf("expected multiline/NUL core_pattern to be rejected")
	}
	if got := sanitizeCorePattern(" core \n"); got != "core" {
		t.Fatalf("sanitizeCorePattern = %q, want core", got)
	}
}

func TestKPPLogSameLineCheck(t *testing.T) {
	// Different lines must NOT match
	separate := "Dec 25 KPPMainApp[1234]: starting\nDec 25 KPPMainApp[9999]: main() returns 0\n"
	if kppLogShowsMainReturned(separate, 1234) {
		t.Fatalf("must not match pid and main() returns on separate lines")
	}
	same := "Dec 25 KPPMainApp[1234]: main() returns 0\n"
	if !kppLogShowsMainReturned(same, 1234) {
		t.Fatalf("expected same-line match")
	}
}

func TestX11ReadReplySkipsStaleErrorAndGuardsOverflow(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	c := &X11Client{conn: clientConn, maxReqBytes: 65536}
	go func() {
		// Consume GetWMName request (24 bytes)
		req := make([]byte, 24)
		_, _ = io.ReadFull(serverConn, req)
		// Send stale error for seq=0 (prior async request)
		var staleErr [32]byte
		staleErr[0] = 0
		staleErr[1] = 3 // BadWindow
		binary.LittleEndian.PutUint16(staleErr[2:4], 0)
		_, _ = serverConn.Write(staleErr[:])
		// Send actual reply for seq=1 with payload "Kindle"
		var reply [32]byte
		reply[0] = 1
		binary.LittleEndian.PutUint16(reply[2:4], 1)
		binary.LittleEndian.PutUint32(reply[4:8], 2)   // 2 extra words = 8 bytes
		binary.LittleEndian.PutUint32(reply[16:20], 6) // valLen = 6
		_, _ = serverConn.Write(reply[:])
		_, _ = serverConn.Write([]byte("Kindle\x00\x00"))
	}()

	name, err := c.GetWMName(0x42)
	if err != nil || name != "Kindle" {
		t.Fatalf("GetWMName() = %q, %v; want Kindle, nil", name, err)
	}

	// Test huge extraWords rejection (prevents 32-bit int overflow / OOM)
	c2Conn, s2Conn := net.Pipe()
	defer c2Conn.Close()
	defer s2Conn.Close()
	c2 := &X11Client{conn: c2Conn, maxReqBytes: 65536}
	go func() {
		req := make([]byte, 8)
		_, _ = io.ReadFull(s2Conn, req)
		var badReply [32]byte
		badReply[0] = 1
		binary.LittleEndian.PutUint16(badReply[2:4], 1)
		binary.LittleEndian.PutUint32(badReply[4:8], 0x40000000) // huge overflow value
		_, _ = s2Conn.Write(badReply[:])
	}()
	if _, err := c2.QueryTree(1); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected overflow error, got %v", err)
	}

	// SetWMName rejects oversized name cleanly
	if err := c2.SetWMName(1, strings.Repeat("a", 70000)); err == nil {
		t.Fatalf("expected oversized SetWMName to fail")
	}
}

func encodeTestInputEvent(evType, evCode uint16, evVal int32) []byte {
	buf := make([]byte, inputEventSize)
	off := inputEventTimevalSize
	binary.LittleEndian.PutUint16(buf[off:off+2], evType)
	binary.LittleEndian.PutUint16(buf[off+2:off+4], evCode)
	binary.LittleEndian.PutUint32(buf[off+4:off+8], uint32(evVal))
	return buf
}

func TestEmergencyWatchSlot1AndStaleCoordReset(t *testing.T) {
	xInfo := inputAbsInfo{Minimum: 0, Maximum: 1000}
	yInfo := inputAbsInfo{Minimum: 0, Maximum: 1000}

	// Build stream:
	// 1. Touch in slot 0 at center (500, 500) -> stays down
	// 2. Touch in slot 1 at bottom-left corner (50, 950) -> holds >= 60ms -> MUST trigger!
	var stream bytes.Buffer
	writeEv := func(ty, cd uint16, v int32) {
		stream.Write(encodeTestInputEvent(ty, cd, v))
	}
	writeEv(evAbs, absMTSlot, 0)
	writeEv(evAbs, absMTTrackID, 1)
	writeEv(evAbs, absMTPosX, 500)
	writeEv(evAbs, absMTPosY, 500)
	writeEv(evSyn, synReport, 0)

	writeEv(evAbs, absMTSlot, 1)
	writeEv(evAbs, absMTTrackID, 2)
	writeEv(evAbs, absMTPosX, 50)
	writeEv(evAbs, absMTPosY, 950)
	writeEv(evSyn, synReport, 0)

	pr, pw := io.Pipe()
	triggered := make(chan string, 1)
	go readCornerHoldEvents(pr, xInfo, yInfo, touchAxisTransform{}, 60*time.Millisecond, func(reason string) {
		select {
		case triggered <- reason:
		default:
		}
	})
	_, _ = pw.Write(stream.Bytes())
	select {
	case <-triggered:
	case <-time.After(1 * time.Second):
		t.Fatalf("expected slot-1 corner hold to trigger emergency watch")
	}
	_ = pw.Close()

	// Second check: previous touch in corner must NOT cause a fresh touch without coords to false-trigger.
	var stream2 bytes.Buffer
	writeEv2 := func(ty, cd uint16, v int32) {
		stream2.Write(encodeTestInputEvent(ty, cd, v))
	}
	// Touch 1 in corner then release
	writeEv2(evAbs, absMTSlot, 0)
	writeEv2(evAbs, absMTTrackID, 1)
	writeEv2(evAbs, absMTPosX, 50)
	writeEv2(evAbs, absMTPosY, 950)
	writeEv2(evSyn, synReport, 0)
	writeEv2(evAbs, absMTTrackID, -1)
	writeEv2(evSyn, synReport, 0)
	// Touch 2 starts with SYN before new coords arrive -> must NOT trigger using stale corner coords
	writeEv2(evAbs, absMTTrackID, 2)
	writeEv2(evSyn, synReport, 0)

	pr2, pw2 := io.Pipe()
	falseTrig := make(chan string, 1)
	go readCornerHoldEvents(pr2, xInfo, yInfo, touchAxisTransform{}, 50*time.Millisecond, func(reason string) {
		falseTrig <- reason
	})
	_, _ = pw2.Write(stream2.Bytes())
	select {
	case r := <-falseTrig:
		t.Fatalf("unexpected false trigger from stale coordinates: %s", r)
	case <-time.After(120 * time.Millisecond):
	}
	_ = pw2.Close()
}
