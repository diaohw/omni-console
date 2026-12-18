package rocketmq

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"
)

// RocketMQ remoting 命令码（与 v4 internal/request.go 保持一致）。
const (
	cmdPullMessage             int16 = 11
	cmdQueryMessage            int16 = 12
	cmdQueryConsumerOffset     int16 = 14
	cmdUpdateConsumerOffset    int16 = 15
	cmdSearchOffsetByTimestamp int16 = 29
	cmdGetMaxOffset            int16 = 30
	cmdGetMinOffset            int16 = 31
	cmdViewMessageByID         int16 = 33
	cmdHeartBeat               int16 = 34
	cmdGetConsumerList         int16 = 38
)

// 响应码。
const (
	respSuccess       int16 = 0
	respError         int16 = 1
	respNoPermission  int16 = 16
	respTopicNotExist   int16 = 17
	respPullNotFound    int16 = 19
	respPullOffsetMoved int16 = 21
	respQueryNotFound   int16 = 22
)

const (
	remotingVersion int16 = 317
	langGo          byte  = 9
)

var opaqueCounter int32

// remotingCommand remoting 协议命令（JSON 编解码，codecType=0）。
type remotingCommand struct {
	Code      int16             `json:"code"`
	Language  any               `json:"language"`
	Version   int16             `json:"version"`
	Opaque    int32             `json:"opaque"`
	Flag      int32             `json:"flag"`
	Remark    string            `json:"remark"`
	ExtFields map[string]string `json:"extFields"`
	Body      []byte            `json:"-"`
}

// remotingInvoke 直连 broker/namesrv 的 remoting 端口，同步发送命令并等待响应。
// 仅支持 JSON 头（与 v4 客户端默认 codecType=0 一致）。
func remotingInvoke(ctx context.Context, addr string, code int16, ext map[string]string, body []byte) (*remotingCommand, error) {
	req := &remotingCommand{
		Code:      code,
		Language:  langGo,
		Version:   remotingVersion,
		Opaque:    atomic.AddInt32(&opaqueCounter, 1),
		Flag:      0,
		ExtFields: ext,
		Body:      body,
	}
	headerJSON, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	body = req.Body
	frameSize := int32(4 + len(headerJSON) + len(body))

	d := net.Dialer{Timeout: 6 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	_ = conn.SetWriteDeadline(time.Now().Add(6 * time.Second))
	if err := writeFrame(conn, frameSize, headerJSON, body); err != nil {
		return nil, err
	}

	_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
	resp, err := readFrame(conn)
	if err != nil {
		return nil, err
	}
	// code 1：消费组暂无在线消费者；17：主题不存在；19：队列无新消息；22：查询无结果。
	// 这些都按正常空结果返回，不向上抛 500。
	if resp.Code != respSuccess && resp.Code != respError &&
		resp.Code != respTopicNotExist && resp.Code != respPullNotFound &&
		resp.Code != respPullOffsetMoved && resp.Code != respQueryNotFound {
		if resp.Remark != "" {
			return resp, fmt.Errorf("broker 响应错误码 %d: %s", resp.Code, resp.Remark)
		}
		return resp, fmt.Errorf("broker 响应错误码 %d", resp.Code)
	}
	return resp, nil
}

// writeFrame 按 remoting 帧格式写入：frameSize | headerLenAndType | header | body。
func writeFrame(w io.Writer, frameSize int32, headerJSON, body []byte) error {
	if err := binary.Write(w, binary.BigEndian, frameSize); err != nil {
		return err
	}
	// 头长度首字节为 codecType=0，后三字节为头长度（BigEndian）。
	headerLen := int32(len(headerJSON))
	if err := binary.Write(w, binary.BigEndian, headerLen); err != nil {
		return err
	}
	if _, err := w.Write(headerJSON); err != nil {
		return err
	}
	if len(body) > 0 {
		_, err := w.Write(body)
		return err
	}
	return nil
}

// readFrame 读取一帧并解析 JSON 头。
func readFrame(r io.Reader) (*remotingCommand, error) {
	var frameSize int32
	if err := binary.Read(r, binary.BigEndian, &frameSize); err != nil {
		return nil, err
	}
	if frameSize <= 4 {
		return nil, errors.New("remoting 帧长度非法")
	}
	frame := make([]byte, frameSize)
	if _, err := io.ReadFull(r, frame); err != nil {
		return nil, err
	}

	oriHeaderLen := int32(binary.BigEndian.Uint32(frame[0:4]))
	headerLen := int(oriHeaderLen & 0xFFFFFF)
	if 4+headerLen > len(frame) {
		return nil, errors.New("remoting 头长度超出帧范围")
	}
	headerData := frame[4 : 4+headerLen]
	body := frame[4+headerLen:]

	var cmd remotingCommand
	if err := json.Unmarshal(headerData, &cmd); err != nil {
		return nil, err
	}
	cmd.Body = body
	return &cmd, nil
}

// offsetFromExt 从响应 extFields 解析位点，缺失或非数字时返回 -1。
func offsetFromExt(cmd *remotingCommand) int64 {
	v, ok := cmd.ExtFields["offset"]
	if !ok || v == "" {
		return -1
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return -1
	}
	return n
}
