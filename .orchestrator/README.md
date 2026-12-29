# Điều phối task Go

Xem [tính năng, kết quả kiểm thử và ví dụ đầu ra](TEST_RESULTS.md) để đọc dashboard, kiểm tra ca chạy và phân biệt kết quả cục bộ với PR gate trên GitHub.

**Mục lục · 7 mục chính**

1. [Chạy bằng Docker Compose](#1-chạy-bằng-docker-compose)
2. [Chạy task ngày và đêm](#2-chạy-task-ngày-và-đêm)
3. [Theo dõi task](#3-theo-dõi-task)
4. [Queue và giới hạn](#4-queue-và-giới-hạn)
5. [Xử lý thay đổi ngoài phạm vi](#5-xử-lý-thay-đổi-ngoài-phạm-vi)
6. [Ngân sách và hạn mức](#6-ngân-sách-và-hạn-mức)
7. [Lịch tùy chọn](#7-lịch-tùy-chọn)

## 1. Chạy bằng Docker Compose

Từ gốc clone Git, chạy hai lệnh sau trên máy có Docker Compose. Image runner có Python, Go, GCC, Git, Codex CLI và gh. Không cần cài các công cụ này lên host để chạy task.

```sh
docker compose -f docker-compose.orchestrator.yml build runner
docker compose -f docker-compose.orchestrator.yml run --rm runner bash
```

Các lệnh sau trong tài liệu chạy trong shell đó. Runner dùng UID 1000, cần quyền ghi clone và .git. Chỉ dùng clone riêng có mã đáng tin cậy, không chứa bí mật production. Go tests có quyền của runner. Repo được mount đọc ghi, còn worktree ở /workspace/wt-orchestrator và cấu hình đăng nhập trong /home/runner nằm trên hai volume riêng. Không xóa volume khi còn worktree hoặc thay đổi chưa commit. Dùng Git trong container để xem worktree. Tránh git worktree prune trên host vì host không thấy đường dẫn container.

Ca ngày dùng [queue.day.jsonl](queue.day.jsonl) và goals/day/. Ca đêm dùng [queue.night.jsonl](queue.night.jsonl) và goals/night/. Cả hai kiểm tra ID và nội dung goal trên hai queue trước khi chạy. Dashboard tổng hợp cả hai ca. Chạy một lệnh độc lập từ host bằng cách thay bash ở trên bằng lệnh cần chạy.

Image ghim Codex CLI 0.120.0 và dùng Landlock vì Docker Desktop chặn namespace của Bubblewrap. Khi đổi phiên bản hoặc máy chạy, kiểm tra sandbox trước khi dùng quota. Nếu lệnh đầu lỗi, dừng và kiểm tra hỗ trợ Landlock của kernel.

```sh
codex sandbox linux -- echo sandbox-ok
python3 -B .orchestrator/night_shift.py --dry-run
python3 -B -m unittest discover -s .orchestrator -v
python3 -B .orchestrator/smoke.py
```

Smoke tạo repo tạm, dùng hai test Go mẫu cho worker-bounds và correlation-boundaries, chạy gate thật trên hai worktree và xóa repo tạm khi kết thúc. Planner, Builder và Verifier được mô phỏng. Ba lệnh Python trên chạy được trước khi đăng nhập Codex hoặc gh.

## 2. Chạy task ngày và đêm

Đăng nhập lần đầu trong container bằng `codex login --device-auth`. Nếu muốn publish qua HTTPS, chạy `gh auth login`, `gh auth setup-git` và cấu hình `git config --global user.name`, `git config --global user.email` trong container.

Worktree lấy từ commit của --base (mặc định master của repo này), không mang thay đổi chưa commit. Đảm bảo base đã có AGENTS.md và .gitignore phù hợp trước khi vận hành. Đồng bộ base theo quy trình Git của nhóm. Đặt --base rõ ràng nếu dùng nhánh khác. Khi publish, tên base phải khớp nhánh đích trên origin.

### Ca ngày — chạy một task theo ID

Trong shell container ở mục 1, chọn ID có cột Shift là `day` và trạng thái `PENDING`. Ví dụ với `http-status` trong [queue.day.jsonl](queue.day.jsonl), chạy lần lượt

```sh
python3 .orchestrator/task_cli.py list --status PENDING
python3 .orchestrator/orchestrator.py http-status --base master
```

Khi thấy `Approve spec and design? [y/N]`, đọc spec và thiết kế. Nhập `y` rồi nhấn Enter để tiếp tục. Nhấn Enter khi để trống sẽ từ chối. Xem kết quả bằng `python3 .orchestrator/task_cli.py show http-status`.

### Ca đêm — chạy theo hàng đợi

```sh
python3 .orchestrator/night_shift.py --budget 100 --rounds 2
```

### Theo dõi cả hai ca

Ca đêm xử lý các ID chưa có trong runs/ hoặc quota.json. Cả hai giữ diff đã stage tại ../wt-orchestrator/<id> trên day/<id> hoặc night/<id> tương ứng. Xem git diff --cached, runs/<id>/state.json, spec.json, review.json và log từng vòng. Mỗi lệnh dùng chung flock không chờ. Mỗi tiến trình con có timeout 900 giây. Khi lỗi hoặc từ chối duyệt, dùng task_cli.py retry để tạo lần chạy mới và giữ worktree cũ. Không tự chạy lại task bị ngắt. Kiểm tra thủ công task RUNNING sau sự cố.

Chỉ thêm --publish ngay từ khi khởi chạy nếu đã cho phép commit, push và tạo Draft PR. Kiểm tra gh auth status, quyền origin và Git identity trước. Runner tìm PR mở theo head/base trước khi tạo. Nếu PR_FAILED, kiểm tra log, commit, remote và PR hiện có trước khi xử lý thủ công. READY_FOR_PR không tự publish lại khi chạy batch lần sau.

## 3. Theo dõi task

Mở `.orchestrator/TASK_STATUS.md` trong VS Code. File cục bộ được tạo lại khi runner chuyển trạng thái, khi batch kết thúc và sau lệnh thay đổi trạng thái. Sau khi sửa Markdown hoặc queue, dùng refresh để cập nhật file. list và show đọc trực tiếp dữ liệu hiện tại kể cả trong lúc chạy.

```sh
python3 .orchestrator/task_cli.py list
python3 .orchestrator/task_cli.py list --status PENDING
python3 .orchestrator/task_cli.py show worker-bounds
python3 .orchestrator/task_cli.py refresh
```

Dùng ID trong queue, không dùng tiền tố số của file. Cột Shift cho biết ca chạy.

| Trạng thái | Cách đọc |
| --- | --- |
| PENDING | Đang chờ chạy |
| RUNNING, PLANNING, DESIGN_GATE, BUILDING, VERIFYING | Bước ghi nhận gần nhất. Kiểm tra log nếu tiến trình bị ngắt |
| READY_FOR_PR | Đã qua gate và review cục bộ |
| DRAFT_PR | Có PR, chưa xác nhận merge |
| MERGED, CLOSED | GitHub xác nhận đã merge hoặc đóng mà chưa merge |
| MODIFIED | Nội dung goal khác snapshot. Xem cột lần chạy gần nhất để biết kết quả cũ |
| NEEDS_HUMAN, SCOPE_BLOCKED, PR_FAILED, INCOMPLETE | Xem show, log và worktree trước khi thử lại |
| RATE_LIMITED | Dừng tới khi hạn mức phục hồi |
| ARCHIVED | Đã đánh dấu lưu trữ, vẫn giữ toàn bộ dữ liệu |

Các lệnh sau chỉ chạy khi runner đã nhả khóa.

- `python3 .orchestrator/task_cli.py retry worker-bounds` đưa task lỗi hoặc MODIFIED về PENDING cho lượt kế tiếp. Mỗi lần thử có ID riêng như worker-bounds-r2, giữ nguyên log, worktree và quota cũ. Batch tính lại units khi bắt đầu. Kiểm tra PR hiện có trước khi chạy lại PR_FAILED hoặc MODIFIED. Không tự publish.
- `python3 .orchestrator/task_cli.py sync worker-bounds` dùng gh để kiểm tra PR của task theo yêu cầu. Không tự gọi GitHub khi xem dashboard.
- `python3 .orchestrator/task_cli.py archive worker-bounds` đánh dấu lưu trữ cho READY_FOR_PR, DRAFT_PR hoặc MERGED. Không xóa file, branch hay worktree.

## 4. Queue và giới hạn

Soạn nội dung theo [hướng dẫn viết goal](goals/README.md) và [mẫu Markdown](goals/_template.md). Xem [ví dụ sửa HTTP status](goals/day/02_http-status.md).

Mỗi dòng JSON có id duy nhất, goal_file đúng ca, scope_files và units nguyên dương. Planner phải giữ nguyên danh sách đã duyệt. Chỉ cho phép file .go dưới cmd/ hoặc internal/. Dùng đường dẫn chính xác, * trong một thành phần hoặc prefix kết thúc bằng /. Gắn "design_gate":true cho thay đổi UI, API breaking hoặc cần quyết định thiết kế. Người soạn queue chịu trách nhiệm phân loại. Batch dừng task đó ở NEEDS_HUMAN. Schema DB nằm ngoài phạm vi runner này.

Gate chạy gofmt -l cmd internal (phải rỗng), go vet ./..., go test -race -count=1 ./... và go build ./... theo thứ tự, dừng ở lỗi đầu tiên. CI vẫn phụ trách PostgreSQL, build image và migration. Bộ lọc credential chỉ nhận diện một số mẫu thông dụng. Review độc lập và kiểm tra của người duyệt vẫn cần thiết.

## 5. Xử lý thay đổi ngoài phạm vi

Mặc định lưu thay đổi ngoài phạm vi dưới dạng Git binary patch và manifest rồi đưa các file đó về HEAD trước gate. --scope block giữ nguyên, --scope revert bỏ thay đổi ngoài scope mà không sao lưu. File Git ignore không nằm trong diff. Quarantine và log có thể chứa dữ liệu nhạy cảm, giữ cục bộ.

```sh
python3 .orchestrator/quarantine_cli.py list
python3 .orchestrator/quarantine_cli.py restore worker-bounds --dry-run
python3 .orchestrator/quarantine_cli.py restore worker-bounds --prefer-patch
python3 .orchestrator/quarantine_cli.py prune worker-bounds --dry-run
```

Restore dùng git apply trên đúng worktree, từ chối khi file đang có thay đổi. Prune bỏ --dry-run sẽ xóa bản lưu của ID đó.

## 6. Ngân sách và hạn mức

Quota tính theo ước lượng cho cả task, trừ trước khi chạy kể cả khi lỗi. --budget chỉ khởi tạo lần đầu. Cảnh báo 50%, 80% một lần, cho phép đúng 90%, chặn vượt 90%. Lỗi giới hạn ghi RATE_LIMITED, exit 75 và khóa các lượt batch sau. Xem alerts.log và quota.json. Chỉ khi đã xác nhận hạn mức phục hồi, lúc không có runner, lưu trữ quota.json ngoài repo rồi bắt đầu kỳ mới. Không tự reset theo ngày.

## 7. Lịch tùy chọn

Sau khi kiểm chứng luồng Codex thật, đặt PATH đầy đủ trong crontab của tài khoản chạy. Ví dụ dưới đây dùng giờ máy Linux, không tự publish. Mỗi lần gọi có thể xử lý hết queue và tiếp tục sau 07h.

```cron
*/30 0-6,23 * * * cd /home/me/go-integration && docker compose -f docker-compose.orchestrator.yml run --rm -T runner python3 .orchestrator/night_shift.py >> /home/me/night-shift.log 2>&1
```

Theo dõi số task READY_FOR_PR, NEEDS_HUMAN và số PR dùng được trước khi thêm vai trò hoặc bật publish tự động.
