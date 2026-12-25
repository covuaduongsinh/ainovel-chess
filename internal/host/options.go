package host

import "log/slog"

type newOptions struct {
	logFile       string
	logAlsoStderr bool
	logAttrs      []slog.Attr
}

// NewOption cấu hình quá trình dựng Host, tài nguyên runtime vẫn do Host nắm giữ.
type NewOption func(*newOptions)

// WithFileLog để Host giữ một phiên log runtime. Log chỉ mở sau khi lấy được quyền chiếm thư mục tiểu thuyết,
// và đóng sau khi mọi log lúc đóng Host đã ghi xong. Mở thất bại thì tiếp tục dùng logger của tiến trình hiện tại,
// bên gọi phải xử lý tường minh lỗi đó qua FileLogError.
func WithFileLog(filename string, alsoStderr bool, attrs ...slog.Attr) NewOption {
	return func(opts *newOptions) {
		opts.logFile = filename
		opts.logAlsoStderr = alsoStderr
		opts.logAttrs = append([]slog.Attr(nil), attrs...)
	}
}
