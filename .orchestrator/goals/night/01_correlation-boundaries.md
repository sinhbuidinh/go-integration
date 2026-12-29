# Kiểm thử biên của X-Correlation-ID

## Mục tiêu

Xác nhận middleware HTTP trong internal/obs/context.go giữ ID hợp lệ và thay ID không hợp lệ trước khi chuyển request tới handler.

## Yêu cầu

Dùng httptest với handler đọc ID từ request context. So sánh ID đó với header phản hồi trong từng trường hợp.

| Đầu vào | Kết quả |
| --- | --- |
| 96 ký tự ASCII hợp lệ | Giữ nguyên |
| 97 ký tự ASCII hợp lệ | Tạo ID mới |
| Chuỗi rỗng hoặc chứa chữ đ | Tạo ID mới |
| Ab9._- | Giữ nguyên |

## Nghiệm thu

- [ ] ID mới khớp biểu thức ^[0-9a-f]{32}$.
- [ ] Test không phụ thuộc vào giá trị ngẫu nhiên cụ thể.
- [ ] go test -race -count=1 ./internal/obs thành công.

Chỉ thêm test. Giữ nguyên quy tắc validation và cấu hình tracing.
