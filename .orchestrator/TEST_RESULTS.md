# Task ngày và đêm trên Docker

[Hướng dẫn mở shell trong container](README.md#1-chạy-bằng-docker-compose) · [Cách thêm goal](goals/README.md)

**Mục lục · 2 mục chính**

1. [Task nào sẽ chạy?](#1-task-nào-sẽ-chạy)
2. [Kết quả kiểm thử cục bộ](#2-kết-quả-kiểm-thử-cục-bộ)
   - [2.1 Ví dụ khi kiểm thử thành công](#21-ví-dụ-khi-kiểm-thử-thành-công)
   - [2.2 Ví dụ khi có lỗi](#22-ví-dụ-khi-có-lỗi)

## 1. Task nào sẽ chạy?

| Ca | Queue và thư mục goal | Cách chạy | Nhánh |
| --- | --- | --- | --- |
| Ngày | [queue.day.jsonl](queue.day.jsonl), [goals/day/](goals/day/) | Chọn một ID, duyệt spec trước khi Builder chạy | `day/<id>` |
| Đêm | [queue.night.jsonl](queue.night.jsonl), [goals/night/](goals/night/) | Chạy lần lượt các task `PENDING` trong ngân sách | `night/<id>` |

Hai runner kiểm tra cả hai queue trước khi chạy. ID trùng, nội dung goal trùng sau khi chuẩn hóa khoảng trắng hoặc đường dẫn goal sai ca đều làm bước kiểm tra thất bại. Hai mô tả khác lời cho cùng một yêu cầu vẫn cần người duyệt phát hiện.

Trong shell của runner, chạy `python3 .orchestrator/task_cli.py list`. Đây là kết quả với ba task mẫu, rút gọn các cột.

| ID | Shift | Run | Trạng thái | Gate | PR |
| --- | --- | --- | --- | --- | --- |
| http-status | day | http-status | PENDING | - | - |
| worker-bounds | night | worker-bounds | PENDING | - | - |
| correlation-boundaries | night | correlation-boundaries | PENDING | - | - |

Chạy `python3 .orchestrator/night_shift.py --dry-run` để xem ID, số units và phạm vi file của ca đêm.

```text
worker-bounds 10 internal/config/worker_test.go
correlation-boundaries 10 internal/obs/correlation_test.go
```

`http-status` thuộc ca ngày nên không xuất hiện. Dry-run liệt kê toàn bộ queue đêm, kể cả task đã chạy. Batch thật còn xét trạng thái và ngân sách. Dùng `python3 .orchestrator/task_cli.py list --status PENDING` và xem cột Shift để đối chiếu.

## 2. Kết quả kiểm thử cục bộ

Ghi nhận ngày 29/12/2026 trên Docker Desktop. Đây là kết quả của lần kiểm thử với ba task mẫu. Dùng `task_cli.py list` để xem trạng thái hiện tại.

| Lệnh đã chạy | Kết quả |
| --- | --- |
| `docker compose -f docker-compose.orchestrator.yml build runner` trên host | Build thành công với Python 3.11.2 và Codex CLI 0.120.0 |
| `codex sandbox linux -- echo sandbox-ok` trong runner | In `sandbox-ok` với Landlock |
| `python3 -m unittest discover -s .orchestrator` | 16/16 đạt, gồm tách ca, duyệt spec, chống trùng trước khi trừ quota, retry, quarantine, ngân sách và xử lý giới hạn |
| `python3 .orchestrator/smoke.py` | 2/2 worktree tạm đạt `READY_FOR_PR` |
| `actionlint .github/workflows/pr-scope-and-secrets.yml` trong image actionlint 1.7.7 | Mã thoát 0 |
| Chạy script kiểm tra diff của workflow trên repo Git tạm | 5/5 đúng kỳ vọng. Cho qua file Go thông thường, chặn `.env`, artifact trong `.orchestrator/runs/`, migration và API key giả |

### 2.1. Ví dụ khi kiểm thử thành công

Phần cuối của unit test trên image đã ghim phiên bản CLI

```text
Ran 16 tests in 3.010s

OK
```

Đầu ra của smoke test trong lần chạy trước khi ghim phiên bản CLI

```text
worker-bounds PLANNING
worker-bounds BUILDING
worker-bounds VERIFYING
worker-bounds READY_FOR_PR
correlation-boundaries PLANNING
correlation-boundaries BUILDING
correlation-boundaries VERIFYING
correlation-boundaries READY_FOR_PR
```

[Smoke test](smoke.py) mô phỏng Planner, Builder và Verifier. Mỗi worktree chạy thật `gofmt -l cmd internal` (đầu ra rỗng), `go vet ./...`, `go test -race -count=1 ./...` và `go build ./...`. Repo tạm được xóa sau khi chạy nên dashboard chính vẫn có thể hiển thị `PENDING`.

### 2.2. Ví dụ khi có lỗi

Nếu cả hai queue cùng khai báo ID `http-status`, thông báo minh họa là `ValueError: Duplicate task ID: http-status`. Giữ task ở một queue và đặt goal trong thư mục cùng ca, sau đó chạy lại `task_cli.py list`.

**Một task đạt gate cục bộ vẫn có thể bị chặn trên GitHub.** Ví dụ, `worker-bounds` được phép sửa `internal/config/worker_test.go` theo queue. Nếu PR từ `night/worker-bounds` thay đổi file đó, [PR scope and secrets](../.github/workflows/pr-scope-and-secrets.yml) bảo vệ toàn bộ `internal/config/` và dự kiến báo lỗi sau.

```text
::error::Sensitive file requires separate review
```

Hãy rà soát phạm vi với người duyệt trước khi publish. Workflow áp dụng cho nhánh nguồn `night/*`, kiểm tra đường dẫn cố định và mẫu secret trên dòng thêm mới, rồi chạy gofmt, vet và test race. Workflow chưa đối chiếu `scope_files` của từng task.

Các lần kiểm thử trên chưa gọi agent thật, tạo Draft PR hoặc chạy GitHub Actions trên GitHub. `READY_FOR_PR` chỉ xác nhận kết quả cục bộ. Xem [bảng trạng thái và cách xử lý](README.md#3-theo-dõi-task) để kiểm tra một lần chạy thật.
