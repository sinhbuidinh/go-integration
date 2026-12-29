# Viết goal cho task

**Mục lục · 4 mục chính**

1. [Tạo file goal](#1-tạo-file-goal)
2. [Thêm task vào queue](#2-thêm-task-vào-queue)
3. [Kiểm tra hai queue](#3-kiểm-tra-hai-queue)
4. [Đối chiếu nội dung đã chạy](#4-đối-chiếu-nội-dung-đã-chạy)

## 1. Tạo file goal

Sao chép [_template.md](_template.md) thành một file UTF-8, ví dụ `worker-timeout.md`. Mỗi goal nên mô tả một thay đổi có thể kiểm thử độc lập.

## 2. Thêm task vào queue

Lưu file trong `day/` và thêm một dòng vào [queue.day.jsonl](../queue.day.jsonl), hoặc dùng `night/` và [queue.night.jsonl](../queue.night.jsonl). Mỗi ID chỉ được dùng một lần trên cả hai ca. Ví dụ cho ca đêm

```json
{"id":"worker-timeout","goal_file":"goals/night/worker-timeout.md","scope_files":["internal/config/worker_test.go"],"units":10}
```

## 3. Kiểm tra hai queue

Trong container chạy `python3 .orchestrator/task_cli.py list` để kiểm tra cả hai queue. Lưu cả file Markdown và queue trong Git.

Đường dẫn tính từ `.orchestrator/`. Chỉ dùng file .md thật trong thư mục đúng ca, không dùng symlink hoặc thành phần .. trong đường dẫn. Runner từ chối các goal trùng nội dung sau khi chuẩn hóa khoảng trắng.

Queue quyết định scope, thứ tự, units và design_gate. Markdown mô tả nghiệp vụ, ràng buộc và tiêu chí nghiệm thu. Không đưa bí mật vào goal vì nội dung được gửi cho agent và lưu tại thư mục runs.

## 4. Đối chiếu nội dung đã chạy

Runner đọc và xác thực toàn bộ goal khi nạp queue, trước khi trừ quota. Thay đổi giữa ca chỉ áp dụng khi nạp queue lần sau. Khi task bắt đầu, runner lưu nội dung vào `runs/<id>/goal.md` và SHA-256 của đúng các byte UTF-8 đó vào trường `goal_sha256` trong state.json. Có thể đối chiếu bằng `sha256sum .orchestrator/runs/<id>/goal.md`.
