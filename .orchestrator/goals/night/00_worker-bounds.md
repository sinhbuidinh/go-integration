# Kiểm thử cấu hình worker

## Mục tiêu

Xác nhận LoadWorker xử lý đúng giới hạn số worker và thời gian chạy job. Tham khảo internal/config/worker.go và các test hiện có trong internal/config/config_test.go.

## Yêu cầu

Viết test dạng bảng. Dùng t.Setenv cho cả WORKER_COUNT và JOB_TIMEOUT trong từng trường hợp để không phụ thuộc vào môi trường máy. Giữ biến còn lại hợp lệ khi kiểm tra một lỗi.

| WORKER_COUNT | JOB_TIMEOUT | Kết quả |
| --- | --- | --- |
| 1 | 0.5s | Count 1, Timeout 500ms |
| 64 | 5s | Count 64, Timeout 5s |
| 0, 65 hoặc abc | 5s | Lỗi chứa WORKER_COUNT |
| 4 | 0s, -1s hoặc abc | Lỗi chứa JOB_TIMEOUT |

## Nghiệm thu

- [ ] Mỗi giá trị trong bảng có một ca kiểm thử riêng.
- [ ] So sánh trực tiếp Count và time.Duration khi thành công.
- [ ] go test -race -count=1 ./internal/config thành công.

Chỉ bổ sung test, giữ nguyên giá trị mặc định và logic cấu hình.
