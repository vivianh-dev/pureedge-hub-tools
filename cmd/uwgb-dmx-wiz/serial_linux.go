package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func openSerial(path string) (*os.File, func(), error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	fail := func(err error) (*os.File, func(), error) { f.Close(); return nil, nil, err }
	if err := unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); err != nil {
		return fail(fmt.Errorf("exclusive serial access: %w", err))
	}
	saved, err := unix.IoctlGetTermios(fd, unix.TCGETS2)
	if err != nil {
		return fail(err)
	}
	attrs := *saved
	attrs.Iflag = unix.PARMRK
	attrs.Oflag, attrs.Lflag = 0, 0
	attrs.Cflag = unix.CLOCAL | unix.CREAD | unix.CS8 | unix.CSTOPB | unix.BOTHER
	attrs.Ispeed, attrs.Ospeed = 250000, 250000
	attrs.Cc[unix.VMIN], attrs.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS2, &attrs); err != nil {
		return fail(err)
	}
	if err := unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH); err != nil {
		unix.IoctlSetTermios(fd, unix.TCSETS2, saved)
		return fail(err)
	}
	return f, func() {
		unix.IoctlSetTermios(fd, unix.TCSETS2, saved)
		f.Close()
	}, nil
}

// PARMRK encodes a break as FF 00 00, an actual FF byte as FF FF,
// and a framing/parity error as FF 00 <nonzero>. Only clean full frames pass.
type frameParser struct {
	state  byte
	synced bool
	bad    bool
	frame  []byte
}

func (p *frameParser) feed(data []byte, emit func([]byte)) {
	appendByte := func(b byte) {
		if p.synced && len(p.frame) < 514 {
			p.frame = append(p.frame, b)
		}
	}
	for _, b := range data {
		switch p.state {
		case 0:
			if b == 255 {
				p.state = 1
			} else {
				appendByte(b)
			}
		case 1:
			switch b {
			case 255:
				appendByte(255)
				p.state = 0
			case 0:
				p.state = 2
			default:
				p.bad = true
				p.state = 0
			}
		case 2:
			p.state = 0
			if b == 0 {
				if p.synced && !p.bad && len(p.frame) == 513 && p.frame[0] == 0 {
					emit(append([]byte(nil), p.frame[1:]...))
				}
				p.synced, p.bad = true, false
				p.frame = p.frame[:0]
			} else {
				p.bad = true
			}
		}
	}
}
