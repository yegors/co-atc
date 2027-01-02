// Package usb is a small user-space USB host layer for Linux.
//
// It talks to the kernel's usbfs interface directly, so co-atc needs neither
// libusb nor cgo. It covers only what SDR receivers need: control transfers
// and one continuous bulk-in stream. There is no bulk-out support, so nothing
// built on this package can send samples to a radio.
//
// Reference: Linux Documentation/driver-api/usb/usb.rst and uapi/linux/usbdevice_fs.h.
package usb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	ioctlControl       = 0xC0185500
	ioctlSubmitURB     = 0x8038550A
	ioctlDiscardURB    = 0x0000550B
	ioctlReapURBNDelay = 0x4008550D
	ioctlClaim         = 0x8004550F
	ioctlRelease       = 0x80045510
	ioctlDriver        = 0xC0105512
	ioctlReset         = 0x00005514
	ioctlClearHalt     = 0x80045515
	ioctlDisconnect    = 0x00005516

	urbTypeBulk = 3

	// Request types for vendor requests addressed to the device.
	VendorIn  = 0xC0
	VendorOut = 0x40
)

// ErrGone reports that the device was unplugged or stopped responding.
var ErrGone = errors.New("usb device disconnected")

// DeviceInfo identifies a connected device.
type DeviceInfo struct {
	Vendor, Product           uint16
	Serial                    string
	Manufacturer, ProductName string
	Port                      string // physical location, e.g. "1-2.1"
	SpeedMbit                 int
	node                      string
}

// List returns the connected devices for which match returns true.
func List(match func(vendor, product uint16) bool) ([]DeviceInfo, error) {
	dirs, err := filepath.Glob("/sys/bus/usb/devices/*")
	if err != nil {
		return nil, err
	}
	var out []DeviceInfo
	for _, dir := range dirs {
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(dir, name))
			return strings.TrimSpace(string(b))
		}
		v, err1 := strconv.ParseUint(read("idVendor"), 16, 16)
		p, err2 := strconv.ParseUint(read("idProduct"), 16, 16)
		if err1 != nil || err2 != nil || !match(uint16(v), uint16(p)) {
			continue
		}
		bus, _ := strconv.Atoi(read("busnum"))
		dev, _ := strconv.Atoi(read("devnum"))
		speed, _ := strconv.Atoi(read("speed"))
		out = append(out, DeviceInfo{
			Vendor: uint16(v), Product: uint16(p),
			Serial: read("serial"), Manufacturer: read("manufacturer"), ProductName: read("product"),
			Port: filepath.Base(dir), SpeedMbit: speed,
			node: fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev),
		})
	}
	return out, nil
}

// Handle is an open device with interface 0 claimed.
type Handle struct {
	fd        int
	closeOnce sync.Once
}

// Open opens a device and claims interface 0, detaching a kernel driver
// (such as the DVB-T driver that grabs RTL2832U sticks) if one is bound.
func Open(info DeviceInfo) (*Handle, error) {
	fd, err := unix.Open(info.node, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", info.node, err)
	}
	h := &Handle{fd: fd}

	var iface uint32
	claim := func() error { return h.ioctl(ioctlClaim, unsafe.Pointer(&iface)) }
	if err = claim(); err == unix.EBUSY {
		// Only a kernel driver can be detached. If another program owns the
		// interface this has no effect and the second claim fails too.
		if drv := boundDriver(info.Port); drv != "" && drv != "usbfs" {
			req := struct {
				iface, code int32
				data        uintptr
			}{0, ioctlDisconnect, 0}
			_ = h.ioctl(ioctlDriver, unsafe.Pointer(&req))
			err = claim()
		}
	}
	if err != nil {
		unix.Close(fd)
		if err == unix.EBUSY {
			return nil, fmt.Errorf("device at %s is in use by another program", info.Port)
		}
		return nil, fmt.Errorf("claim interface: %w", err)
	}
	return h, nil
}

func boundDriver(port string) string {
	m, _ := filepath.Glob("/sys/bus/usb/devices/" + port + ":*.0/driver")
	if len(m) == 0 {
		return ""
	}
	target, _ := os.Readlink(m[0])
	return filepath.Base(target)
}

// Close releases the device. Streams must have ended first.
func (h *Handle) Close() error {
	h.closeOnce.Do(func() {
		var iface uint32
		_ = h.ioctl(ioctlRelease, unsafe.Pointer(&iface))
		unix.Close(h.fd)
	})
	return nil
}

func (h *Handle) ioctl(req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(h.fd), req, uintptr(arg))
		switch e {
		case 0:
			return nil
		case unix.EINTR:
			continue
		case unix.ENODEV, unix.ESHUTDOWN:
			return ErrGone
		default:
			return e
		}
	}
}

// Control performs a control transfer and returns the number of bytes moved.
func (h *Handle) Control(reqType, request uint8, value, index uint16, data []byte) (int, error) {
	type ctrl struct {
		reqType, request     uint8
		value, index, length uint16
		timeoutMs            uint32
		data                 unsafe.Pointer
	}
	c := ctrl{reqType, request, value, index, uint16(len(data)), 1000, nil}
	if len(data) > 0 {
		c.data = unsafe.Pointer(&data[0])
	}
	for {
		n, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(h.fd), ioctlControl, uintptr(unsafe.Pointer(&c)))
		switch e {
		case 0:
			return int(n), nil
		case unix.EINTR:
			continue
		case unix.ENODEV, unix.ESHUTDOWN:
			return 0, ErrGone
		default:
			return 0, fmt.Errorf("usb control request %d: %w", request, e)
		}
	}
}

// Reset performs a USB port reset of this device only.
func (h *Handle) Reset() error { return h.ioctl(ioctlReset, nil) }

// ClearHalt clears a stalled endpoint.
func (h *Handle) ClearHalt(endpoint uint8) error {
	ep := uint32(endpoint)
	return h.ioctl(ioctlClearHalt, unsafe.Pointer(&ep))
}

// urb mirrors struct usbdevfs_urb on 64-bit Linux.
type urb struct {
	typ, endpoint uint8
	_             [2]byte
	status        int32
	flags         uint32
	_             [4]byte
	buffer        uintptr
	length        int32
	actual        int32
	startFrame    int32
	packets       int32
	errorCount    int32
	signr         uint32
	context       uintptr
}

const stallTimeout = 2 * time.Second

// ReadBulk keeps `count` transfers of `size` bytes queued on a bulk-in
// endpoint and calls fn with each completed buffer, in order. fn must copy
// what it needs and return quickly: the buffer is requeued straight after.
// It returns when ctx ends, or with an error if the device fails or stalls.
func (h *Handle) ReadBulk(ctx context.Context, endpoint uint8, size, count int, fn func([]byte)) error {
	// URBs live outside the Go heap because the kernel keeps their addresses.
	urbMem, err := unix.Mmap(-1, 0, count*int(unsafe.Sizeof(urb{})), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
	if err != nil {
		return err
	}
	defer unix.Munmap(urbMem)
	urbs := unsafe.Slice((*urb)(unsafe.Pointer(&urbMem[0])), count)

	// Buffers mapped from the device let the controller write to them
	// directly. Older kernels lack this, so fall back to ordinary memory.
	mem, err := unix.Mmap(h.fd, 0, size*count, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		mem, err = unix.Mmap(-1, 0, size*count, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
		if err != nil {
			return err
		}
	}
	defer unix.Munmap(mem)

	pending := 0
	submit := func(i int) error {
		u := &urbs[i]
		*u = urb{typ: urbTypeBulk, endpoint: endpoint, length: int32(size), context: uintptr(i)}
		u.buffer = uintptr(unsafe.Pointer(&mem[i*size]))
		if err := h.ioctl(ioctlSubmitURB, unsafe.Pointer(u)); err != nil {
			return fmt.Errorf("submit transfer: %w", err)
		}
		pending++
		return nil
	}
	reap := func() (*urb, error) {
		var p *urb
		if err := h.ioctl(ioctlReapURBNDelay, unsafe.Pointer(&p)); err != nil {
			return nil, err
		}
		pending--
		return p, nil
	}
	// The kernel must be done with the memory before it is unmapped.
	defer func() {
		for i := range urbs {
			_ = h.ioctl(ioctlDiscardURB, unsafe.Pointer(&urbs[i]))
		}
		for deadline := time.Now().Add(time.Second); pending > 0 && time.Now().Before(deadline); {
			if _, err := reap(); err == unix.EAGAIN {
				h.wait(20)
			} else if err != nil {
				break
			}
		}
	}()

	for i := 0; i < count; i++ {
		if err := submit(i); err != nil {
			return err
		}
	}
	last := time.Now()
	for ctx.Err() == nil {
		u, err := reap()
		if err == unix.EAGAIN {
			if time.Since(last) > stallTimeout {
				return errors.New("no data from device for 2 s")
			}
			h.wait(100)
			continue
		}
		if err != nil {
			return err
		}
		last = time.Now()
		if u.status != 0 {
			e := unix.Errno(-u.status)
			if e == unix.ENODEV || e == unix.ESHUTDOWN || e == unix.EPROTO {
				return ErrGone
			}
			return fmt.Errorf("bulk transfer: %w", e)
		}
		i := int(u.context)
		fn(mem[i*size : i*size+int(u.actual)])
		if err := submit(i); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (h *Handle) wait(ms int) {
	fds := []unix.PollFd{{Fd: int32(h.fd), Events: unix.POLLOUT}}
	_, _ = unix.Poll(fds, ms)
}
