//go:build linux

package platform

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

// deleteNFTTable is "nft delete table" on our table, for a host that has no nft any more: the kernel
// keeps the rules when the program goes. Without such a table, or nftables, there is nothing to do.
func deleteNFTTable() error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_NETFILTER)
	if errors.Is(err, unix.EPROTONOSUPPORT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("netlink socket: %w", err)
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 2}); err != nil {
		return fmt.Errorf("netlink timeout: %w", err)
	}
	if err := unix.Sendto(fd, nftDeleteBatch(), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return fmt.Errorf("send to nftables: %w", err)
	}
	answer := make([]byte, 8192)
	n, _, err := unix.Recvfrom(fd, answer, 0)
	if err != nil {
		return fmt.Errorf("no answer from nftables: %w", err)
	}
	messages, err := syscall.ParseNetlinkMessage(answer[:n])
	if err != nil || len(messages) == 0 || messages[0].Header.Type != unix.NLMSG_ERROR || len(messages[0].Data) < 4 {
		return fmt.Errorf("unknown answer from nftables: %x", answer[:n])
	}
	switch errno := syscall.Errno(-int32(binary.NativeEndian.Uint32(messages[0].Data))); errno {
	case 0, unix.ENOENT, unix.EOPNOTSUPP:
		return nil
	default:
		return fmt.Errorf("delete nft table: %w", errno)
	}
}

// nftDeleteBatch is the deletion between the two messages that mark a transaction.
func nftDeleteBatch() []byte {
	var batch []byte
	order := binary.NativeEndian
	add := func(kind, flags uint16, family byte, resource uint16, payload []byte) {
		batch = order.AppendUint32(batch, uint32(unix.SizeofNlMsghdr+4+len(payload)))
		batch = order.AppendUint16(batch, kind)
		batch = order.AppendUint16(batch, unix.NLM_F_REQUEST|flags)
		batch = append(batch, 0, 0, 0, 0, 0, 0, 0, 0) // sequence number and sender
		batch = append(batch, family, unix.NFNETLINK_V0)
		batch = binary.BigEndian.AppendUint16(batch, resource)
		batch = append(batch, payload...)
	}
	var name []byte
	name = order.AppendUint16(name, uint16(4+len(nftTableName)+1))
	name = order.AppendUint16(name, unix.NFTA_TABLE_NAME)
	name = append(append(name, nftTableName...), 0)
	for len(name)%4 != 0 {
		name = append(name, 0)
	}
	add(unix.NFNL_MSG_BATCH_BEGIN, 0, unix.AF_UNSPEC, unix.NFNL_SUBSYS_NFTABLES, nil)
	add(unix.NFNL_SUBSYS_NFTABLES<<8|unix.NFT_MSG_DELTABLE, unix.NLM_F_ACK, unix.NFPROTO_INET, 0, name)
	add(unix.NFNL_MSG_BATCH_END, 0, unix.AF_UNSPEC, unix.NFNL_SUBSYS_NFTABLES, nil)
	return batch
}
