# รายงานตรวจสอบระบบ (System Audit) และการจัดโครงสร้าง Backend

วันที่: 2026-12-18
Branch: `feat/thaidoc-ocr` (base `8cca537`)
ขอบเขต: ทั้ง repository — Next.js frontend, Go backend, Docker/Podman deploy, scripts, docs

## 1) สรุปผู้บริหาร

พบปัญหาสำคัญด้านความปลอดภัยของการยืนยันตัวตน 3 ข้อ (critical) ที่ทำให้ผู้ไม่ได้รับอนุญาตเข้าเป็น `ADMIN` ได้จากค่าตั้งต้นที่มากับ repo/deploy ปัจจุบัน และมีข้อควรปรับปรุงด้านการส่งไฟล์ (stored XSS), build context ที่มีไฟล์ `.env`, และ dependency ที่มีช่องโหว่

นอกจากนี้ได้จัดโครงสร้าง backend ใหม่จาก flat package เดียว 111 ไฟล์เป็น layered packages (`cmd/server` + `internal/<domain>` + `tests`) โดยไม่เปลี่ยนพฤติกรรม และผ่าน `go build`, `go vet`, `go test ./...` รวมถึงชุดทดสอบที่ใช้ MySQL จริง (podman MySQL 8.4)

**สรุปจำนวนข้อค้นพบ:** Critical 3 · High 5 · Medium 8 · Low ~13

> หมายเหตุ: ยังไม่ได้แก้ไขช่องโหว่ด้านความปลอดภัย/พฤติกรรมในรอบนี้ นอกจากการเพิ่ม `deploy/.env*` ใน `.dockerignore` และปรับ path ตามโครงสร้างใหม่เท่านั้น

---

## 2) Critical

### C1 — Test-login backdoor ทำงานเมื่อเปิด Google Auth แต่ไม่ได้ใส่ client ID/secret
- **หลักฐาน:** `backend/internal/auth/google_auth.go:167-172` (`googleTestLoginEnabled`), `:363-387` (`googleLoginHandler` สร้าง session เป็น `admin@kku.ac.th` โดยไม่ผ่าน Google)
- **สภาพจริง:** `deploy/.env` ตั้ง `GOOGLE_AUTH_ENABLED=true` แต่ `GOOGLE_AUTH_CLIENT_ID` และ `GOOGLE_AUTH_CLIENT_SECRET` ว่าง → ใครก็ตามที่เข้า `/backend/api/v1/auth/google/login` จะได้ session `admin@kku.ac.th` (role คำนวณจาก `googleRoleForEmail` → `ADMIN` เพราะ list ว่าง)
- **ผลกระทบ:** เข้าถึงและแก้ไขข้อมูลทั้งหมดได้โดยไม่ต้องยืนยันตัวตน
- **แนวทางแก้:** ปิด test login โดยค่าเริ่มต้น เปิดได้เฉพาะเมื่อมี flag เฉพาะ (`GOOGLE_AUTH_TEST_LOGIN=true`) และปฏิเสธการทำงานเมื่อ `AUTH_REQUIRED=true`; ตรวจ client ID/secret ให้ครบก่อนถือว่า configured; ตั้งค่า `deploy/.env` ให้ใช้ credential จริงหรือปิด `GOOGLE_AUTH_ENABLED`

### C2 — บัญชี Google ที่ผ่านโดเมนกลายเป็น `ADMIN` อัตโนมัติเมื่อไม่ได้ตั้ง allow/role list
- **หลักฐาน:** `backend/internal/auth/google_auth.go:234-258` (`googleRoleForEmail`): ถ้า `GOOGLE_AUTH_ADMIN_EMAILS` และ `GOOGLE_AUTH_STAFF_EMAILS` ว่างทั้งคู่ จะคืน `"ADMIN"`
- **ผลกระทบ:** เมื่อตั้ง client ID/secret จริง บัญชีใดก็ตามในโดเมนที่อนุญาต (หรือทุกบัญชีถ้าไม่ได้ตั้ง `GOOGLE_AUTH_ALLOWED_DOMAINS`/`ALLOWED_EMAILS`) เป็น admin ทันที
- **แนวทางแก้:** default เป็น `VIEWER` (least privilege) หรือบังคับให้ต้องมีรายชื่อ admin/staff อย่างน้อยหนึ่งรายการก่อนเปิดใช้; ระบุ allowed domains/emails ให้ชัดใน `.env.example` และ deploy docs

### C3 — Backend เชื่อ header `X-Auth-Request-User`/`X-Auth-Request-Role` โดยไม่มี trusted proxy และ API เปิดพอร์ตตรง
- **หลักฐาน:** `backend/internal/auth/auth.go:54-79`; `docker-compose.yml` publishes API `8080:8080`; `deploy/DEPLOY_PODMAN.md` / compose; `.env.example`
- **ผลกระทบ:** ผู้ที่ยิงถึง API โดยตรงสามารถปลอม header เป็น `X-Auth-Request-Role: ADMIN` ได้ (ในโหมด SSO/header) และใน dev compose ที่ `AUTH_REQUIRED=false` ค่าเริ่มต้นคือ `ADMIN` ให้ทุกคน
- **แนวทางแก้:** รับเฉพาะ request จาก reverse proxy ที่เชื่อถือได้ (ตรวจ source IP/network), ลบการ publish API port ออกนอก host/network, และบังคับ `AUTH_REQUIRED=true` ใน compose ที่ใช้งานจริง

---

## 3) High

| ID | ข้อค้นพบ | หลักฐาน | แนวทางแก้ |
|---|---|---|---|
| H1 | `docker-compose.yml` ค่าเริ่มต้นเปิด API เป็น `ADMIN` โดยไม่ต้องล็อกอิน (`AUTH_REQUIRED=false`, publish `8080`) | `docker-compose.yml` | ตั้ง `AUTH_REQUIRED=true` เป็น default สำหรับ compose ที่ไม่ใช่ dev หรือแยก compose dev ออกจาก production และไม่ publish API port |
| H2 | Stored XSS: เก็บ `Content-Type` จาก upload โดยตรง แล้วเสิร์ฟ `Content-Disposition: inline` | `backend/internal/api/documents.go:128,264`, `backend/internal/api/documents_read.go:110-114` | ตรวจ/กำหนด MIME จาก allowlist (`application/pdf`, รูปภาพ) หรือส่งเป็น attachment + `X-Content-Type-Options: nosniff` |
| H3 | ไฟล์ `.env` จริง `deploy/.env`, `deploy/ocr/.env` อยู่ใน Docker build context (web build ใช้ context `.`) | `.dockerignore`, `Dockerfile` (`COPY . .`) | **แก้แล้วในรอบนี้** ที่ `.dockerignore` เพิ่ม `deploy/.env*` และ `deploy/ocr/.env*`; ควร rotate secret ทั้งหมดที่เคยอยู่ใน context (`MYSQL_PASSWORD`, `OCR_API_KEY`, `SETTINGS_ENCRYPTION_KEY`, `GOOGLE_AUTH_CLIENT_SECRET`) |
| H4 | ไม่มี security headers (CSP, X-Frame-Options, Referrer-Policy, nosniff, HSTS) | `next.config.ts` | เพิ่ม `headers()` ใน `next.config.ts` หรือตั้งที่ reverse proxy |
| H5 | Frontend image รันเป็น root, คัดลอก devDependencies ไป production, ไม่มี healthcheck | `Dockerfile` (runner stage) | ใช้ `npm ci --omit=dev`, `USER node`, เพิ่ม `HEALTHCHECK`, และใช้ `.next/standalone` |

---

## 4) Medium

| ID | ข้อค้นพบ | หลักฐาน | แนวทางแก้ |
|---|---|---|---|
| M1 | `npm test` ล้มบน Node 22.22.1 (`ERR_UNKNOWN_FILE_EXTENSION` สำหรับ `.ts` โดยไม่มี Amaro/loader) | `package.json` (`node --test "src/**/*.test.ts"`) | ใช้ `tsx`/`node --experimental-strip-types` หรือ compile ก่อนรัน และ pin Node version |
| M2 | ไม่มี CI (ไม่มี `.github/workflows`) | repo | เพิ่ม workflow รัน `go vet`, `go test`, `npm test`, `npm run build`, `tsc --noEmit` |
| M3 | Google session/state เก็บใน memory แบบไม่มีขอบเขต/ไม่มี rate limit, restart แล้วหาย | `backend/internal/auth/google_auth.go` (`Sessions`, `States` maps) | จำกัดจำนวน/อายุ, เพิ่ม rate limit ที่ login/callback, พิจารณา persistent store |
| M4 | `BACKEND_INTERNAL_URL` ถูก bake ตอน build (rewrite ใน `next.config.ts`) แต่ compose ตั้ง runtime env ด้วย | `next.config.ts`, `docker-compose.yml` (`web.environment`) | ตั้งarg build ให้สอดคล้อง หรือใช้ runtime proxy handler |
| M5 | `src/proxy.ts` matcher ข้าม path ที่มี `.` (`.*\..*`) และยิง backend `/auth/session` ทุก request | `src/proxy.ts:27-44,59` | จำกัด matcher ให้ชัด, cache ผล session สั้น ๆ หรือตรวจใน server component |
| M6 | Logout hardcode `/oauth2/sign_out` และไม่มีเอกสาร env `NEXT_PUBLIC_LOGOUT_URL` | `src/app/profile/page.tsx:14`, `src/components/app-shell.tsx:98` | ใส่ใน `.env.example`/README และรองรับ logout ของ Google auth โดยตรง |
| M7 | เอกสารไม่ตรงกับโค้ด (migration path, คำสั่งรัน/ทดสอบ, ชื่อโดเมน `docflow` vs `kku.pasitgut.com`, sample PDF) | `README.md`, `CLAUDE.md` | ปรับปรุงเอกสารต่อเนื่อง (อัปเดต path backend ใหม่แล้วบางส่วน) |
| M8 | Dev compose publish MySQL `3307` ด้วยรหัสเริ่มต้น `docflow`/`root-docflow` | `docker-compose.yml` | ผูกเป็น `127.0.0.1:3307` และบังคับรหัสผ่านผ่าน env |

## 5) Low

- Upload area ไม่มี focus ring ชัดเจน (a11y)
- Navbar มี label ซ้ำและไม่มี skip link
- Dialog ใช้ role ปลอมแทน `role="dialog"`/`aria-modal`
- การซ่อนเมนูตั้งค่าทำฝั่ง client เท่านั้น (backend ต้องบังคับ role ด้วย)
- 401 ถูกแสดงเป็นสถานะ offline
- ค้นหาล่าสุดแชร์ผ่าน localStorage ร่วมกันทุกผู้ใช้
- `public/sample-command.pdf` เปิดสาธารณะ
- สคริปต์ deploy กับเอกสารไม่ตรงกัน
- Polling ไม่มี backoff
- Google Fonts ทำให้ build ต้องมี network
- `.env.example` ขาดตัวแปรบางส่วน (เช่น `NEXT_PUBLIC_LOGOUT_URL`, `GOOGLE_DRIVE_FOLDER_ID` มีแล้วแต่ไม่ครบทุกตัว)
- `npm audit`: 9 ช่องโหว่ (8 moderate, 1 critical — `cross-spawn` critical อยู่ใน dev tooling, `semver`/`minimatch` moderate); แก้ด้วย `npm audit fix` และพิจารณาอัปเดต dependency

---

## 6) การจัดโครงสร้าง Backend ใหม่

เดิม: `backend/` เป็น Go package เดียว (`package main`) จำนวน 111 ไฟล์ `.go` ปะปนกันทั้งหมด

ใหม่: แยกตามเลเยอร์/โดเมน โดย dependency เป็น acyclic (`cmd -> internal/<domain> -> internal/{config,model,database,auth,thai,textutil,httpx}`)

```
backend/
├── cmd/server/main.go          # entrypoint + cron scheduler
├── internal/
│   ├── api/                    # router, handlers (documents_read/update/directory), route audit
│   ├── audit/                  # audit log, details, system checks
│   ├── auth/                   # header auth + Google OAuth
│   ├── config/                 # env/config
│   ├── database/               # check, migrations (embed), migrations/*.sql, schema.dbml
│   ├── directory/              # people, positions, matching, confirmations, API
│   ├── document/               # store, processing, extraction, queue, retry, status, expiry
│   ├── extraction/             # thaidoc OCR client + contract + metadata
│   ├── httpx/                  # date/params helpers
│   ├── importer/               # Google Drive + folder import automation
│   ├── model/                  # shared models/constants
│   ├── profile/                # user profile
│   ├── report/                 # PDF/report/workload
│   ├── search/                 # document search
│   ├── settings/               # OCR/Drive settings + secret box
│   ├── textutil/               # text helpers
│   ├── thai/                   # Thai date/format
│   └── usersync/               # external user sync
├── tests/                      # รวมเทสต์ทั้งหมด (package tests) + testdata
├── scripts/                    # ocr_worker.py, report_pdf.py
├── assets/fonts/               # ฟอนต์รายงาน PDF
├── one-ocr/                    # คงเดิม
├── Dockerfile
└── go.mod / go.sum
```

**การเปลี่ยนแปลงที่เกี่ยวข้อง:**
- `backend/Dockerfile`: build `./cmd/server`, copy `scripts/*.py` และ `assets/fonts`, ตั้ง `OCR_SCRIPT=/app/scripts/ocr_worker.py`, `REPORT_PDF_SCRIPT=/app/scripts/report_pdf.py`, `REPORT_FONTS_DIR=/app/fonts`
- `scripts/start-backend.ps1` + `scripts/test-start-services.ps1`: build `./cmd/server`
- `README.md`, `CLAUDE.md`: อัปเดตคำสั่ง `go run ./cmd/server` และ path migration/ไฟล์
- `backend/internal/document/processing.go`: default `OCR_SCRIPT` → `scripts/ocr_worker.py`
- `backend/internal/report/files.go`: default `REPORT_PDF_SCRIPT`/`REPORT_FONTS_DIR` → `scripts/report_pdf.py`, `assets/fonts`
- `backend/tests/profile_test.go`: ปรับ helper สแกน audit action ให้เดินทั้ง tree `..`
- `.dockerignore`: เพิ่ม `deploy/.env*`, `deploy/ocr/.env*`

**ผลการตรวจสอบ (จาก `/home/ubuntu/projects/kku-order/backend`):**
- `gofmt` ไม่มีไฟล์ค้างรูปแบบ
- `go vet ./...` ผ่าน
- `go build ./...` ผ่าน
- `go test -count=1 ./...` ผ่านทั้งหมด รวมชุดทดสอบที่ต้องใช้ MySQL (`DOCFLOW_TEST_DSN` ชี้ podman MySQL 8.4 ที่ `/docflow_test`) → `ok document-command-center/backend/tests` (~7s)
- `npx tsc --noEmit` ผ่าน (frontend ไม่ได้แก้ไขพฤติกรรม)
- ยังไม่ได้รัน `npm test` ให้ผ่านเพราะเป็นปัญหา environment/loader ของ Node 22.22.1 (ดู M1)
- ยังไม่ได้ commit/push/deploy — การเปลี่ยนแปลงอยู่ใน working tree

## 8) การอัปเดตเวอร์ชันล่าสุด (2026-12-18)

อัปเดต dependency, base image, toolchain และ 문서ให้เป็นเวอร์ชันล่าสุดที่เข้ากันได้ พร้อมทดสอบใหม่ทั้งหมด:

- **Frontend (npm):** `next` 16.5.3, `eslint-config-next` 16.5.3, `react`/`react-dom` 19.3.1, `eslint` 10.17.0, `tailwindcss`/`@tailwindcss/postcss` 4.3.5, `@types/react` 19.3.4, `@types/node` 26.6.12, `typescript` 6.0.3
  - ใช้ TypeScript 6.0.3 เพราะ `eslint-config-next@16.5.3` / `typescript-eslint@8.76` ยังไม่รองรับ TS 7.0 (แจ้งเตือนชัดเจนตอน `npm run lint`)
  - `npm audit` → **0 vulnerabilities** (แก้ `cross-spawn` critical และ `semver` moderate ด้วย `npm audit fix`)
  - เพิ่ม `engines.node: ">=26.0.0"` และแก้ `scripts/check-readiness.ps1` ให้ตรวจจาก `package.json` — `npm test` ผ่าน **100/100** บน Node.js 26.15.1 (Node 22.22.1 บนเครื่อง dev ไม่รองรับ TypeScript runner)
- **Backend (Go):** `gin` 1.12.0, `go-sql-driver/mysql` 1.11.0, `excelize/v2` 2.11.1, `google.golang.org/api` 0.319.0, `gorm` 1.31.2, `gorm.io/driver/mysql` 1.6.0, `golang.org/x/net` 0.65.0 (และ transitive packages ตาม `go get -u ./...` + `go mod tidy`)
- **Docker/Python:** frontend `node:26-alpine`; backend `golang:1.27-alpine` + `python:3.15-slim` + `weasyprint==70.0`; OCR proxy `caddy:2.11.9-alpine`; MySQL คง `mysql:8.4` (LTS line ล่าสุด)
- **Scripts/Docs:** แก้ `scripts/check-readiness.ps1` และ `scripts/test-readiness.ps1` ให้ใช้ `go run ./cmd/server --check-db` และตรวจ Node 26; แก้ `scripts/README.md`, `README.md`, `CLAUDE.md`, comment ใน `schema.dbml`
- **ผลตรวจสอบหลังอัปเดต:**
  - `npm test` ผ่าน 100 tests · `npx tsc --noEmit -p .` ผ่าน · `npm run lint` ผ่าน (0 errors, 2 warnings เดิม) · `npm run build` ผ่าน
  - `go build ./...`, `go vet ./...`, `go test -count=1 ./...` ผ่านทั้งหมดรวม MySQL tests
  - `podman build` สำเร็จทั้ง `docflow-api` และ `docflow-web`; รัน `report_pdf.py` ภายใน image ได้ไฟล์ `%PDF-1.7` ด้วย WeasyPrint 70.0 และ image ใช้ Node v26.15.1
- **หมายเหตุ:** ข้อค้นพบด้านความปลอดภัย C1–C3, H1–H5 และ M2–M8 ยังไม่ได้แก้ไขในรอบนี้ (นอกเหนือจาก `.dockerignore` ที่เพิ่ม `deploy/.env*`)

## 7) ลำดับการแก้ที่แนะนำ

1. แก้ C1–C3 และ rotate secret ที่อยู่ใน build context (H3) ก่อนนำขึ้น production
2. แก้ H1–H2 (auth default + MIME/inline) และเพิ่ม security headers (H4)
3. เพิ่ม CI (M2) และซ่อม `npm test` (M1) พร้อม `npm audit fix`
4. จัดบ้านเอกสาร/env ให้ตรง (M6, M7) และปรับ Docker frontend (H5)
