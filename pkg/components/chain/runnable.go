// Package chain 提供可组合的小型执行原语（Runnable / Sequence）。
package chain

import "context"

// Runnable 是统一的可调用单元：输入 → 输出。
type Runnable[Input, Output any] interface {
	Invoke(context.Context, Input) (Output, error)
}

// Func 把普通函数适配为 Runnable。
type Func[Input, Output any] func(context.Context, Input) (Output, error)

func (f Func[Input, Output]) Invoke(ctx context.Context, input Input) (Output, error) {
	return f(ctx, input)
}

// Sequence 串联两个 Runnable：Input → Middle → Output。
type Sequence[Input, Middle, Output any] struct {
	First  Runnable[Input, Middle]
	Second Runnable[Middle, Output]
}

// Invoke 依次执行 First 与 Second。
func (s Sequence[Input, Middle, Output]) Invoke(ctx context.Context, input Input) (Output, error) {
	middle, err := s.First.Invoke(ctx, input)
	if err != nil {
		var zero Output
		return zero, err
	}
	return s.Second.Invoke(ctx, middle)
}
