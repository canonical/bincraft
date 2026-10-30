// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package hostnet

import (
	"encoding/binary"
	"syscall"
	"testing"
)

// route is the struct rtmsg of one RTM_NEWROUTE message.
type route struct {
	family, dstLen, table, typ uint8
	flags                      uint32
}

// dump encodes routes as a netlink dump, each message with an RTA_OIF
// attribute after its rtmsg, as the kernel sends them, and NLMSG_DONE.
func dump(routes ...route) []byte {
	var b []byte

	msg := func(typ uint16, data []byte) {
		hdr := make([]byte, syscall.SizeofNlMsghdr)
		binary.NativeEndian.PutUint32(hdr[0:4], uint32(len(hdr)+len(data)))
		binary.NativeEndian.PutUint16(hdr[4:6], typ)
		binary.NativeEndian.PutUint16(hdr[6:8], syscall.NLM_F_MULTI)
		b = append(b, hdr...)
		b = append(b, data...)
	}

	for _, r := range routes {
		data := make([]byte, syscall.SizeofRtMsg, syscall.SizeofRtMsg+8)
		data[0], data[1], data[4], data[5], data[7] = r.family, r.dstLen, r.table, syscall.RTPROT_BOOT, r.typ
		binary.NativeEndian.PutUint32(data[8:12], r.flags)
		// RTA_OIF: length 8, type 4, ifindex 2.
		data = binary.NativeEndian.AppendUint16(data, 8)
		data = binary.NativeEndian.AppendUint16(data, syscall.RTA_OIF)
		data = binary.NativeEndian.AppendUint32(data, 2)
		msg(syscall.RTM_NEWROUTE, data)
	}

	msg(syscall.NLMSG_DONE, make([]byte, 4))

	return b
}

func TestHasDefaultRoute(t *testing.T) {
	const main = syscall.RT_TABLE_MAIN

	subnet := route{syscall.AF_INET, 24, main, syscall.RTN_UNICAST, 0}
	local := route{syscall.AF_INET, 32, syscall.RT_TABLE_LOCAL, syscall.RTN_LOCAL, 0}

	for _, tc := range []struct {
		name   string
		routes []route
		want   bool
	}{
		{"nothing", nil, false},
		{"only the subnet and local", []route{subnet, local}, false},
		{"IPv4 default", []route{subnet, {syscall.AF_INET, 0, main, syscall.RTN_UNICAST, 0}}, true},
		{"IPv6 default", []route{subnet, {syscall.AF_INET6, 0, main, syscall.RTN_UNICAST, 0}}, true},
		{"default in another table", []route{{syscall.AF_INET, 0, 252, syscall.RTN_UNICAST, 0}}, true},
		{"unreachable default", []route{{syscall.AF_INET6, 0, main, syscall.RTN_UNREACHABLE, 0}}, false},
		{"blackhole default", []route{{syscall.AF_INET, 0, main, syscall.RTN_BLACKHOLE, 0}}, false},
		{"default on a link that is down", []route{{syscall.AF_INET, 0, main, syscall.RTN_UNICAST, rtnhFLinkdown}}, false},
		{"dead default", []route{{syscall.AF_INET, 0, main, syscall.RTN_UNICAST, syscall.RTNH_F_DEAD}}, false},
		{"default in the local table", []route{{syscall.AF_INET, 0, syscall.RT_TABLE_LOCAL, syscall.RTN_UNICAST, 0}}, false},
		{"one down, one up", []route{
			{syscall.AF_INET, 0, main, syscall.RTN_UNICAST, rtnhFLinkdown},
			{syscall.AF_INET, 0, main, syscall.RTN_UNICAST, 0},
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hasDefaultRoute(dump(tc.routes...))
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("hasDefaultRoute = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestHasDefaultRoute_Truncated(t *testing.T) {
	b := dump(route{syscall.AF_INET, 0, syscall.RT_TABLE_MAIN, syscall.RTN_UNICAST, 0})
	if _, err := hasDefaultRoute(b[:syscall.SizeofNlMsghdr+4]); err == nil {
		t.Error("hasDefaultRoute of a truncated dump succeeded")
	}
}
