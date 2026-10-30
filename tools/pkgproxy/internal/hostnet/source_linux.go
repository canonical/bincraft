// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package hostnet

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"syscall"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// rtnetlink constants the syscall package does not define.
const (
	rtmgrpLink      = 0x1   // RTMGRP_LINK
	rtmgrpIPv4Route = 0x40  // RTMGRP_IPV4_ROUTE
	rtmgrpIPv6Route = 0x400 // RTMGRP_IPV6_ROUTE
	rtnhFLinkdown   = 0x10  // RTNH_F_LINKDOWN
)

// sysSource is the host's Source: rtnetlink for the routes and their
// changes, and sysfs for the radios.
type sysSource struct {
	rfkillRoot string
}

// NewSource returns the host's Source. It does not touch the host: what
// cannot be read fails when a Watcher asks.
func NewSource() (Source, error) {
	return &sysSource{rfkillRoot: rfkillRoot}, nil
}

func (s *sysSource) AirplaneMode() (bool, error) {
	return airplaneMode(s.rfkillRoot)
}

// DefaultRoute dumps the routing tables, IPv4 and IPv6, over rtnetlink.
func (s *sysSource) DefaultRoute() (bool, error) {
	b, err := syscall.NetlinkRIB(syscall.RTM_GETROUTE, syscall.AF_UNSPEC)
	if err != nil {
		return false, l10n.D.Errorf("cannot list the routes: %w", os.NewSyscallError("netlink", err))
	}

	return hasDefaultRoute(b)
}

// hasDefaultRoute reports whether a dump of RTM_NEWROUTE messages has a
// usable default route: a unicast route to everywhere (prefix length 0),
// in a table other than the local one, whose next hop is neither dead nor
// on a link that is down. A route whose link lost its carrier stays in the
// table, flagged RTNH_F_LINKDOWN; an "unreachable" or "blackhole" default
// is not unicast.
func hasDefaultRoute(b []byte) (bool, error) {
	msgs, err := syscall.ParseNetlinkMessage(b)
	if err != nil {
		return false, l10n.D.Errorf("cannot parse the routes: %w", err)
	}

	for _, m := range msgs {
		if m.Header.Type != syscall.RTM_NEWROUTE || len(m.Data) < syscall.SizeofRtMsg {
			continue
		}

		// struct rtmsg: family, dst_len, src_len, tos, table, protocol,
		// scope and type, one byte each, then the flags.
		family, dstLen, table, typ := m.Data[0], m.Data[1], m.Data[4], m.Data[7]
		flags := binary.NativeEndian.Uint32(m.Data[8:12])

		if family != syscall.AF_INET && family != syscall.AF_INET6 {
			continue
		}

		if dstLen == 0 && table != syscall.RT_TABLE_LOCAL && typ == syscall.RTN_UNICAST && flags&(syscall.RTNH_F_DEAD|rtnhFLinkdown) == 0 {
			return true, nil
		}
	}

	return false, nil
}

// Subscribe opens an rtnetlink socket in the groups of link, IPv4 route and
// IPv6 route changes. Its messages are only read to be noticed.
func (s *sysSource) Subscribe(ctx context.Context) (<-chan struct{}, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, l10n.D.Errorf("cannot open a netlink socket: %w", os.NewSyscallError("socket", err))
	}

	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: rtmgrpLink | rtmgrpIPv4Route | rtmgrpIPv6Route}); err != nil {
		_ = syscall.Close(fd)

		return nil, l10n.D.Errorf("cannot watch the routes: %w", os.NewSyscallError("bind", err))
	}

	// A non-blocking descriptor makes a File that Go's poller reads, so
	// that Close, once ctx is done, ends the Read below.
	f := os.NewFile(uintptr(fd), "rtnetlink")
	ch := make(chan struct{}, 1)
	stop := context.AfterFunc(ctx, func() { _ = f.Close() })

	go func() {
		defer close(ch)
		defer stop()

		buf := make([]byte, 1<<16)

		for {
			_, err := f.Read(buf)
			if err != nil && !errors.Is(err, syscall.ENOBUFS) {
				// ENOBUFS: messages were lost, which is a change too.
				_ = f.Close()

				return
			}

			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()

	return ch, nil
}
