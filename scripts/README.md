# คู่มือสคริปต์ DocFlow

## เปิดหน้าต่างค้างบน Windows

ดับเบิลคลิกไฟล์ **`.cmd`** เพื่อเปิดหน้าต่างสำหรับใช้งาน หน้าต่างจะค้างหลังทำงานสำเร็จหรือเกิดข้อผิดพลาด เพื่อให้อ่านผลและข้อความ error ได้ ปิดเองด้วย `exit` หรือปุ่มปิดหน้าต่าง

ทุก `.ps1` มี `.cmd` ชื่อเดียวกันรองรับ และส่ง parameter ต่อให้สคริปต์เดิม หากเรียก `.cmd` จาก terminal ที่เปิดอยู่ จะใช้หน้าต่างนั้น หากต้องการเปิดหน้าต่างแยก ใช้ `Start-Process` ตามตัวอย่างด้านล่าง

ไฟล์ `.ps1` ใช้สำหรับเรียกจาก PowerShell ที่เปิดอยู่หรือระบบอัตโนมัติ ไม่มีการหยุดรอท้ายงาน หากเรียกด้วย `powershell.exe -File` แล้วต้องการค้างหน้าต่างเอง ให้เพิ่ม `-NoExit` ก่อน `-File`

ตัวเปิด `.cmd` เปลี่ยน working directory ไป root ของโปรเจกต์ให้เสมอ จึงรองรับการดับเบิลคลิกและ path ที่มีช่องว่าง

## เตรียม Windows VM

- Node.js พร้อม npm ตามข้อกำหนด Next.js ใน `package-lock.json`
- Go ตาม `backend/go.mod` สำหรับ build backend และตรวจฐานข้อมูล
- MySQL พร้อม database/user และ `DB_DSN` ที่เชื่อมจาก VM ได้
- `.env.local` ที่ root โดยเริ่มจาก `.env.example` หรือใช้ `backend/.env.local` หากไม่มีไฟล์ที่ root
- Google Cloud CLI สำหรับล็อกอิน Google Drive ครั้งแรก
- Python, Poppler (`pdfinfo`, `pdftoppm`) และ WeasyPrint พร้อม native libraries สำหรับงานเอกสาร/รายงานที่ใช้เครื่องมือเหล่านี้
- PowerShell 7 (`pwsh.exe`) สำหรับ `verify-sample-pdfs` ซึ่งใช้ multipart upload ผ่าน `-Form`; สคริปต์ Windows อื่นใช้ Windows PowerShell 5.1

เพิ่มเครื่องมือใน `PATH` และเปลี่ยน URL/path จาก Docker ให้ Windows ใช้ได้ เช่น database host, OCR URL และไฟล์ Google Drive credential ดูรายละเอียด config เพิ่มเติมใน [README หลัก](../README.md)

## ลำดับเริ่มใช้งาน

ตัวอย่างคำสั่งต่อไปนี้รันจาก root ของโปรเจกต์

1. ดับเบิลคลิก `check-readiness.cmd` ก่อนเปิด service ต้องได้ `DATABASE_OK` และ `READINESS_OK`
2. หากใช้ Drive ให้ตั้งค่าบัญชีตามหัวข้อ Google Drive ด้านล่างหนึ่งครั้ง
3. ดับเบิลคลิก `start-backend.cmd` แล้วรอ API พร้อม
4. ดับเบิลคลิก `start-frontend.cmd` แล้วเปิด `http://<VM-IP>:3030`
5. ตรวจ proxy ที่ `http://<VM-IP>:3030/backend/health` ต้องได้สถานะ `ok`

หากเปิดจาก PowerShell ให้ใช้คำสั่งนี้เพื่อเปิด backend/frontend คนละหน้าต่าง:

```powershell
Start-Process -FilePath .\scripts\start-backend.cmd
Start-Process -FilePath .\scripts\start-frontend.cmd
```

เปิด inbound TCP พอร์ต frontend ใน Windows Firewall และกฎ network ของ VM เพื่อให้เครื่องอื่นเข้าถึงได้ โดย `check-readiness` ไม่ได้ตรวจ firewall จากภายนอก

## รายการสคริปต์ทั้งหมด

| สคริปต์หลัก | ตัวเปิดหน้าต่างค้าง | หน้าที่ |
| --- | --- | --- |
| `check-readiness.ps1` | `check-readiness.cmd` | ตรวจ Node.js/npm, Go, config, พอร์ต และ MySQL ด้วย `SELECT 1` |
| `start-backend.ps1` | `start-backend.cmd` | Build Go เป็น `build/docflow-api.exe` แล้วเปิด API พอร์ต 8080 |
| `start-frontend.ps1` | `start-frontend.cmd` | ติดตั้ง npm dependencies หากยังไม่มี, build Next.js แล้วเปิดเว็บพอร์ต 3030 |
| `setup-google-drive.ps1` | `setup-google-drive.cmd` | ล็อกอิน/ใช้ credential เดิม ตรวจ refresh token และบันทึก config Drive |
| `verify-stack.ps1` | `verify-stack.cmd` | เปิด Docker Compose ด้วย `up -d --build` แล้วตรวจ health, migration และ frontend proxy |
| `verify-sample-pdfs.ps1` | `verify-sample-pdfs.cmd` | Upload PDF ตัวอย่างและรอผลประมวลผลจาก API จริง |
| `test-start-services.ps1` | `test-start-services.cmd` | ทดสอบสคริปต์เปิด service ด้วย fixture โดยไม่เปิด service จริง |
| `test-readiness.ps1` | `test-readiness.cmd` | ทดสอบสคริปต์ตรวจความพร้อม โดยจำลอง runtime และผลตรวจฐานข้อมูล |
| `test-google-drive-setup.ps1` | `test-google-drive-setup.cmd` | ทดสอบ setup Drive ด้วยบัญชี/token จำลอง ไม่ล็อกอิน Google จริง |
| `test-launchers.test.mjs` | ใช้ Node.js จาก terminal | ตรวจว่าตัวเปิด `.cmd` ส่ง parameter ถูกและค้างหลังสำเร็จ/ล้มเหลว |
| `deploy-vm.sh` | ใช้ Bash บน macOS/Linux | Build Docker image, ส่งผ่าน SSH แล้ว deploy บน Linux VM |

## ตรวจความพร้อมและฐานข้อมูล

```powershell
Start-Process -FilePath .\scripts\check-readiness.cmd
Start-Process -FilePath .\scripts\check-readiness.cmd -ArgumentList '-FrontendPort 4040 -BackendPort 9090'
```

ต้องตรวจตอน frontend/backend ยังไม่เปิด มิฉะนั้นจะรายงานพอร์ตถูกใช้งาน การตรวจ MySQL ใช้ตัวโหลด environment ของ backend เดิม: environment ใน process มาก่อน `.env.local` ที่ root และใช้ `backend/.env.local` เมื่อไม่มีไฟล์ root

ตรวจฐานข้อมูลด้วย `SELECT 1` โดยไม่รัน migration หรือเปิด worker ไม่แสดง DSN/รหัสผ่าน จำกัดเวลาต่อฐานข้อมูล/อ่าน/เขียน 10 วินาที เวลาสำหรับ compile หรือ download Go modules ไม่รวมใน timeout นี้

สคริปต์นี้ไม่ยืนยันสิทธิ์สร้าง/แก้ตาราง และไม่ตรวจ OCR, Drive, SMTP หรือการเข้าถึงจากเครื่องอื่น

## เปิด frontend/backend และเปลี่ยนพอร์ต

```powershell
# ค่าเริ่มต้น: API 8080 และเว็บ 3030
Start-Process -FilePath .\scripts\start-backend.cmd
Start-Process -FilePath .\scripts\start-frontend.cmd

# ทางเลือก: API 9090 และเว็บ 4040
Start-Process -FilePath .\scripts\start-backend.cmd -ArgumentList '-Port 9090'
Start-Process -FilePath .\scripts\start-frontend.cmd -ArgumentList '-Port 4040 -BackendUrl http://localhost:9090'
```

เลือกใช้ชุดพอร์ตใดชุดหนึ่ง ไม่ต้องเปิดทั้งสองชุดพร้อมกัน Frontend เรียก API ผ่าน `/backend` โดย proxy ไป `BackendUrl` บน VM จึงไม่อ้าง localhost ของเครื่องผู้ใช้

ครั้งถัดไปข้าม build ได้เมื่อ source, dependencies และ config ที่มีผลต่อ build ไม่เปลี่ยน:

```powershell
Start-Process -FilePath .\scripts\start-backend.cmd -ArgumentList '-SkipBuild'
Start-Process -FilePath .\scripts\start-frontend.cmd -ArgumentList '-SkipBuild'
```

หากใช้พอร์ตอื่นให้ส่ง `-Port` และ `-BackendUrl` ตามเดิม เปลี่ยน backend URL ต้อง build frontend ใหม่ ส่วนเปลี่ยนเฉพาะพอร์ต frontend ใช้ build เดิมได้ หากแก้ npm dependencies ให้รัน `npm ci` ก่อน build ใหม่

หยุด service ด้วย `Ctrl+C` การปิดหน้าต่าง service จะหยุดโปรเซสนั้นด้วย หน้าต่างที่ค้างหลัง service หยุดไม่ได้หมายความว่า service ยังทำงาน สคริปต์ไม่ restart service ให้เองและไม่ได้ติดตั้งเป็น Windows Service หรือเปิดหลัง reboot

## เชื่อม Google Drive ครั้งเดียว

```powershell
Start-Process -FilePath .\scripts\setup-google-drive.cmd -ArgumentList '-AccountEmail your-email@gmail.com'
```

ครั้งแรกต้องมี Google Cloud CLI และล็อกอินผ่านเบราว์เซอร์ สคริปต์เก็บ credential ไว้ที่ `secrets/google-drive-oauth.json` จำกัดสิทธิ์อ่านไฟล์ให้บัญชี Windows ผู้ตั้งค่าและ SYSTEM แล้วตรวจว่า refresh token ใช้งานได้และอีเมลตรงกับบัญชี Drive

เมื่อสำเร็จจะแสดง `GOOGLE_DRIVE_OK` และบันทึก `GOOGLE_DRIVE_ACCOUNT_EMAIL` กับ absolute path ของ `GOOGLE_DRIVE_CREDENTIALS_FILE` ลงไฟล์ environment เดิมโดยรักษาค่าอื่นไว้ รันซ้ำจะใช้ credential เดิม ไม่เขียนทับและไม่เปิดล็อกอินใหม่

จากนั้น restart backend, แชร์โฟลเดอร์ให้บัญชีระบบเป็น **Editor**, เปิดหน้า **ตั้งค่า → Google Drive**, ทดสอบโฟลเดอร์ และเปิดนำเข้าอัตโนมัติตามเวลาที่ต้องการ Backend ต่ออายุ access token ให้อัตโนมัติเมื่อทำงาน ไม่ต้องรัน setup ทุกครั้ง

หาก Google เพิกถอนสิทธิ์หรือเกิด `invalid_grant` ให้ย้าย credential เดิมไปเก็บอย่างปลอดภัย แล้วรัน setup ใหม่ ห้าม commit credential และบัญชี Windows ที่รัน backend ต้องอ่านไฟล์ได้ หากใช้ Docker/Podman ต้อง mount secret และใช้ path ภายใน container ตาม README หลัก

## ตรวจ Docker stack และ PDF ตัวอย่าง

`verify-stack.cmd` ใช้กับ Docker Compose ต้องมี Docker ที่เปิดใช้งานอยู่ สคริปต์จะ build/start stack จริง รวมถึงการเริ่ม backend ซึ่งรัน migration ตามพฤติกรรมปกติ และตรวจ frontend พอร์ต **3000** กับ API **8080** อย่าเปิดทับ native service ที่ใช้พอร์ตเดียวกัน ผลผ่านคือ `STACK_OK`

`verify-sample-pdfs.cmd` ต้องมี PowerShell 7 และ API ที่พอร์ต **8080** พร้อมไฟล์ `malicious_file__open_with_care.pdf` และ `kku.pdf` ในโฟลเดอร์แม่ของ root โปรเจกต์ ผลผ่านคือ `SAMPLE_PDFS_OK`

**การทดสอบ PDF เขียนข้อมูลจริง**: upload ด้วย `overwrite=true` และรอประมวลผลได้ถึง 20 นาทีต่อไฟล์ ใช้กับระบบทดสอบที่เตรียมไว้

## รันชุดทดสอบสคริปต์

ดับเบิลคลิก `test-start-services.cmd`, `test-readiness.cmd` หรือ `test-google-drive-setup.cmd` เพื่ออ่านผลในหน้าต่างค้าง หรือรันแบบจบงานแล้วคืนการควบคุม:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-start-services.ps1
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-readiness.ps1
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-google-drive-setup.ps1
node --test .\scripts\test-launchers.test.mjs
```

ชุดทดสอบ launcher ใช้ Windows พร้อม Node.js, Windows PowerShell และ PowerShell 7 โดยเปิดโปรเซสทดสอบแบบซ่อนหน้าต่างและใช้ fixture แทน service จริง ส่วน Go database tests รัน `go test ./tests -run TestCheckDatabase` จากโฟลเดอร์ `backend` (ต้องมี Node.js 26 ขึ้นไปสำหรับ frontend tests)

## Deploy จาก macOS/Linux ไป Linux VM

`deploy-vm.sh` เป็น workflow Docker/SSH สำหรับ Linux VM ไม่ใช่ตัวเปิด service บน Windows ต้องมี Docker Buildx, SSH/SCP และ tracked files ที่ commit แล้ว สคริปต์ build image `linux/amd64` ในเครื่อง ส่งไป VM และใช้ Docker Compose เปิด API/web โดย build image ใหม่ทุกครั้ง

```bash
VM=user@your-linux-vm VM_DIR=path/on/vm bash scripts/deploy-vm.sh
```

กำหนด `VM` และ `VM_DIR` ให้ถูกก่อนรัน สคริปต์มีค่าเริ่มต้นของเครื่อง deploy เดิมอยู่ในไฟล์ รันจาก terminal ที่เปิดอยู่เพื่อเก็บผลลัพธ์ให้อ่านหลังจบงาน ไม่มี Windows `.cmd` สำหรับ workflow นี้ ดูรายละเอียด deployment ใน [DEPLOY_PODMAN.md](../DEPLOY_PODMAN.md)
