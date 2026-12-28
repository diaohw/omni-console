package sqlexec

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestStatementTimeout 语句超时的设置与 ctx 叠加：0 表示不限，负数按 0 处理。
func TestStatementTimeout(t *testing.T) {
	prev := StatementTimeout()
	t.Cleanup(func() { SetStatementTimeout(prev) })

	// 0 = 不限：ctx 不设截止时间
	SetStatementTimeout(0)
	if d := StatementTimeout(); d != 0 {
		t.Fatalf("设为 0 后应返回 0，实际 %s", d)
	}
	ctx, cancel := stmtCtx(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("不限时不应给 ctx 设截止时间")
	}

	// 负数按不限处理
	SetStatementTimeout(-5 * time.Second)
	if d := StatementTimeout(); d != 0 {
		t.Fatalf("负数应收敛为 0，实际 %s", d)
	}

	// 正数：到点后 ctx 报 DeadlineExceeded，而不是一直挂着
	SetStatementTimeout(40 * time.Millisecond)
	ctx2, cancel2 := stmtCtx(context.Background())
	defer cancel2()
	if _, ok := ctx2.Deadline(); !ok {
		t.Fatal("设置上限后 ctx 应带截止时间")
	}
	select {
	case <-ctx2.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 未按设置的上限超时")
	}
	if !errors.Is(ctx2.Err(), context.DeadlineExceeded) {
		t.Fatalf("超时错误应为 DeadlineExceeded，实际 %v", ctx2.Err())
	}
}
