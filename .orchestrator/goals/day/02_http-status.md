# Ghi nhận đúng HTTP status trong middleware observability

## Bối cảnh

Trong internal/obs/context.go, response.WriteHeader cập nhật code mỗi lần được gọi. Nếu handler gửi 400 rồi 500, client nhận 400 nhưng log, metric và span có thể ghi 500.

## Mục tiêu

Ghi nhận mã phản hồi cuối cùng đầu tiên theo hành vi của net/http. Write trước WriteHeader ngầm gửi 200. Phản hồi thông tin 103 phải được chuyển tiếp và vẫn cho phép gửi mã chính thức sau đó.

## Trường hợp kiểm thử

| Thao tác | Mã cần ghi nhận |
| --- | --- |
| Handler trả về ngay | 200 |
| Write body rồi WriteHeader(500) | 200 |
| WriteHeader(400) rồi WriteHeader(500) | 400 |
| 103 rồi 201 | 201 |
| 204 | 204 |

## Nghiệm thu

- [ ] Có regression test chứng minh lỗi trước khi sửa.
- [ ] Kiểm tra cả mã ghi nhận và hành vi gửi phản hồi, bao gồm chuyển tiếp 103. Dùng writer hỗ trợ nhiều header nếu cần.
- [ ] Giữ nguyên body, chữ ký middleware, tên và label metric.
- [ ] go test -race -count=1 ./internal/obs thành công.

Không thêm dependency, thay đổi API hay thiết kế lại tracing.
