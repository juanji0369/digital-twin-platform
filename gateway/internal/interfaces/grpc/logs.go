package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

func (g *Client) accessLogFiles(ctx context.Context, c pb.GatewayServiceClient) error {
	st, err := c.AccessLogFiles(ctx)
	if err != nil {
		return err
	}
	// 在同一条双向流上处理日志列表和下载请求。流收发失败时返回给重连循环。
	for {
		req, err := st.Recv()
		if err != nil {
			return err
		}
		if err = g.logRequest(req, st); err != nil {
			return err
		}
	}
}

func (g *Client) logRequest(req *pb.AppLogMessage, st grpc.BidiStreamingClient[pb.GatewayLogMessage, pb.AppLogMessage]) error {
	out := &pb.GatewayLogMessage{RequestId: req.RequestId}
	failure := func(code codes.Code) error { out.Body = nil; out.Code = uint32(code); return st.Send(out) }
	// 读取失败时同时更新本地日志读状态和这次远程请求的错误码。
	readFailure := func(err error) error {
		fmt.Fprintln(os.Stderr, err)
		g.LogRead(diagnostics.FileErrorCode(err, "FILE_READ_ERROR"))
		return failure(codes.Internal)
	}
	// 列表请求只回文件名和大小。下载请求走后面的文件内容分块流程。
	if req.GetListLogFilesReq() != nil {
		files, err := diagnostics.List(g.LogDir)
		if err != nil {
			return readFailure(err)
		}
		list := &pb.ListLogFilesResp{}
		for _, file := range files {
			list.List = append(list.List, &pb.LogFileInfo{FileName: file.Name, Size: uint64(file.Size)})
		}
		g.LogRead("OK")
		out.Body = &pb.GatewayLogMessage_ListLogFilesResp{ListLogFilesResp: list}
		return st.Send(out)
	}
	if req.GetLogFileReq() == nil {
		return failure(codes.InvalidArgument)
	}
	// 文件缺失和参数错误直接转为请求错误，实际读取失败才更新日志读状态。
	name := req.GetLogFileReq().FileName
	file, size, err := diagnostics.Open(g.LogDir, name)
	if errors.Is(err, os.ErrNotExist) {
		return failure(codes.NotFound)
	}
	if errors.Is(err, os.ErrInvalid) {
		return failure(codes.InvalidArgument)
	}
	if err != nil {
		return readFailure(err)
	}
	defer file.Close()
	// 先返回文件名和大小，平台可以据此接收后续数据块。
	out.Body = &pb.GatewayLogMessage_LogFileResp{LogFileResp: &pb.LogFileResp{Data: &pb.LogFileResp_File{File: &pb.LogFileInfo{FileName: filepath.Base(file.Name()), Size: uint64(size)}}}}
	if err = st.Send(out); err != nil {
		return err
	}
	// 只发送打开时读取到的文件大小，避免追读持续追加的日志。
	for left := size; left > 0; {
		// 每条数据消息最多装 64 KiB，并沿用同一个请求 ID。
		chunk := make([]byte, min(left, 65536))
		if _, err = io.ReadFull(file, chunk); err != nil {
			return readFailure(err)
		}
		out.Body = &pb.GatewayLogMessage_LogFileResp{LogFileResp: &pb.LogFileResp{Data: &pb.LogFileResp_Chunk{Chunk: chunk}}}
		if err = st.Send(out); err != nil {
			return err
		}
		left -= int64(len(chunk))
	}
	g.LogRead("OK")
	return nil
}
