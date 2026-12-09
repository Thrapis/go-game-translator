package steamdepot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/net/websocket"
)

// Message and field numbers come from Valve's Steam protobuf schemas
// (SteamDatabase/Protobufs, steam/enums_clientserver.proto and steammessages_base.proto).
const (
	protoMessage       = 1 << 31
	msgMulti           = 1
	msgServiceResponse = 147
	msgServiceRequest  = 151
	msgLogonResponse   = 751
	msgLoggedOff       = 757
	msgDepotKeyRequest = 5438
	msgDepotKeyReply   = 5439
	msgLogon           = 5514
	msgProductRequest  = 8903
	msgProductResponse = 8904
	msgAppTokenRequest = 8905
	msgAppTokenReply   = 8906
	resultOK           = 1
	maxCMMessage       = 16 << 20
)

type steamCM struct {
	conn      *websocket.Conn
	client    *http.Client
	steamID   uint64
	sessionID uint64
	job       uint64
	pending   []byte
}

type cmReply struct {
	steamID   uint64
	sessionID uint64
	job       uint64
	result    uint64
	body      []byte
}

func (cm *steamCM) send(message uint32, body []byte, method string) error {
	header := binary.LittleEndian.AppendUint64([]byte{1<<3 | 1}, cm.steamID)
	header = appendNumber(header, 2, cm.sessionID)
	if message != msgLogon {
		cm.job++
		header = binary.LittleEndian.AppendUint64(append(header, 10<<3|1), cm.job)
	}
	if method != "" {
		header = appendBytes(header, 12, []byte(method))
	}
	packet := binary.LittleEndian.AppendUint32(nil, message|protoMessage)
	packet = binary.LittleEndian.AppendUint32(packet, uint32(len(header)))
	packet = append(append(packet, header...), body...)
	if message == msgLogon {
		defer clear(packet)
	}
	return websocket.Message.Send(cm.conn, packet)
}

func (cm *steamCM) receive(ctx context.Context, want uint32) (cmReply, error) {
	for {
		if err := ctx.Err(); err != nil {
			return cmReply{}, err
		}
		var data []byte
		if len(cm.pending) > 0 {
			if len(cm.pending) < 4 {
				return cmReply{}, errors.New("truncated Steam message bundle")
			}
			size := binary.LittleEndian.Uint32(cm.pending)
			cm.pending = cm.pending[4:]
			if size < 4 || size > uint32(len(cm.pending)) {
				return cmReply{}, errors.New("invalid Steam message bundle length")
			}
			data, cm.pending = cm.pending[:size], cm.pending[size:]
		} else if err := websocket.Message.Receive(cm.conn, &data); err != nil {
			if ctx.Err() != nil {
				return cmReply{}, ctx.Err()
			}
			return cmReply{}, err
		}

		if len(data) < 4 {
			return cmReply{}, errors.New("truncated Steam message")
		}
		message := binary.LittleEndian.Uint32(data)
		if message&protoMessage == 0 {
			continue
		}
		message &^= protoMessage
		if message != want && message != msgMulti && message != msgLoggedOff {
			continue
		}
		if len(data) < 8 {
			return cmReply{}, errors.New("truncated Steam protobuf message")
		}
		headerSize := binary.LittleEndian.Uint32(data[4:])
		if headerSize > uint32(len(data)-8) {
			return cmReply{}, errors.New("truncated Steam protobuf header")
		}
		body := data[8+headerSize:]
		switch message {
		case msgLoggedOff:
			return cmReply{}, errors.New("Steam ended the session")
		case msgMulti:
			if len(cm.pending) != 0 {
				return cmReply{}, errors.New("unexpected nested Steam message bundle")
			}
			var err error
			cm.pending, err = unpackCM(body)
			if err != nil {
				return cmReply{}, err
			}
			continue
		}

		reply := cmReply{body: body}
		err := walkFields(data[8:8+headerSize], func(tag, n uint64, _ []byte) error {
			switch tag {
			case 1<<3 | 1:
				reply.steamID = n
			case 2 << 3:
				reply.sessionID = n
			case 11<<3 | 1:
				reply.job = n
			case 13 << 3:
				reply.result = n
			}
			return nil
		})
		if err != nil {
			return cmReply{}, err
		}
		if want == msgLogonResponse || reply.job == cm.job {
			return reply, nil
		}
	}
}

func unpackCM(data []byte) ([]byte, error) {
	var size uint64
	var body []byte
	err := walkFields(data, func(tag, n uint64, b []byte) error {
		switch tag {
		case 1 << 3:
			size = n
		case 2<<3 | 2:
			body = b
		}
		return nil
	})
	if err != nil || size == 0 {
		return body, err
	}
	if size > maxCMMessage {
		return nil, errors.New("Steam message bundle is too large")
	}
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	unpacked, err := readLimited(reader, int64(size))
	if err != nil {
		return nil, err
	}
	if uint64(len(unpacked)) != size {
		return nil, errors.New("Steam message bundle size mismatch")
	}
	return unpacked, nil
}

type steamLogonError struct{ result uint64 }

func (e steamLogonError) Error() string {
	return fmt.Sprintf("Steam logon failed (result %d)", e.result)
}

func (e steamLogonError) rejectedCredential() bool {
	switch e.result {
	case 5, 26, 27, 126: // InvalidPassword, Revoked, Expired, CachedCredentialInvalid
		return true
	}
	return false
}

func (cm *steamCM) logon(ctx context.Context, account steamAccount) (uint32, error) {
	// SteamID for the public universe and anonymous-user account type.
	cm.steamID = 1<<56 | 10<<52
	body := appendNumber(nil, 1, 65580) // protocol_version
	body = appendBytes(body, 6, []byte("english"))
	if account.name != "" {
		// Public universe, individual account, desktop instance. The server
		// supplies the account ID after checking the approved token.
		cm.steamID = 1<<56 | 1<<52 | 1<<32
		var remember uint64
		if account.remember {
			remember = 1
		}
		body = appendNumber(body, 8, remember) // should_remember_password
		body = appendBytes(body, 50, []byte(account.name))
		body = appendNumber(body, 102, 1) // supports_rate_limit_response
		body = appendBytes(body, 108, account.refresh)
		defer clear(body)
	}
	if err := cm.send(msgLogon, body, ""); err != nil {
		return 0, err
	}
	reply, err := cm.receive(ctx, msgLogonResponse)
	if err != nil {
		return 0, err
	}
	var result, cell uint64
	err = walkFields(reply.body, func(tag, n uint64, _ []byte) error {
		switch tag {
		case 1 << 3:
			result = n
		case 7 << 3:
			cell = n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if result != resultOK || reply.steamID == 0 {
		return 0, steamLogonError{result: result}
	}
	cm.steamID, cm.sessionID = reply.steamID, reply.sessionID
	return uint32(cell), nil
}

func setCMDeadline(ctx context.Context, conn *websocket.Conn) func() {
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	return func() { stop() }
}

func appendNumber(dst []byte, field, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(dst, field<<3), value)
}

func appendBytes(dst []byte, field uint64, value []byte) []byte {
	dst = binary.AppendUvarint(dst, field<<3|2)
	dst = binary.AppendUvarint(dst, uint64(len(value)))
	return append(dst, value...)
}
