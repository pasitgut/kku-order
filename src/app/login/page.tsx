"use client";

import Image from "next/image";
import { FormEvent, useState } from "react";
import { useRouter } from "next/navigation";

export default function LoginPage() {
  const router = useRouter();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [message, setMessage] = useState("");
  const [pending, setPending] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setMessage("");
    setPending(true);
    try {
      const response = await fetch("/backend/api/v1/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, password }),
      });
      if (response.ok) {
        router.replace("/");
        return;
      }
      setMessage(response.status === 401
        ? "อีเมลหรือรหัสผ่านไม่ถูกต้อง"
        : response.status === 429
          ? "ลองเข้าสู่ระบบบ่อยเกินไป กรุณารอสักครู่แล้วลองใหม่"
          : "ระบบเข้าสู่ระบบไม่พร้อมใช้งาน กรุณาลองใหม่อีกครั้ง");
    } catch {
      setMessage("เชื่อมต่อระบบเข้าสู่ระบบไม่ได้ กรุณาตรวจสอบการเชื่อมต่อแล้วลองใหม่");
    } finally {
      setPending(false);
    }
  }

  return <main className="flex min-h-[100dvh] items-center justify-center bg-[var(--canvas)] px-4 py-10 sm:px-6">
    <section className="w-full max-w-[460px] overflow-hidden rounded-2xl border border-[var(--line)] bg-white shadow-[0_20px_60px_rgba(24,52,76,0.12)]">
      <div className="bg-[var(--bar)] px-7 py-7 text-white sm:px-10 sm:py-9">
        <div className="flex items-center gap-4">
          <Image src="/brand/college-of-computing.png" alt="วิทยาลัยการคอมพิวเตอร์ มหาวิทยาลัยขอนแก่น" width={305} height={89} priority className="h-10 w-auto" />
          <span className="h-9 w-px bg-white/25" />
          <span className="text-lg font-semibold tracking-wide">DocFlow</span>
        </div>
        <p className="mt-7 text-sm font-light text-[var(--bar-muted)]">วิทยาลัยการคอมพิวเตอร์ มหาวิทยาลัยขอนแก่น</p>
        <h1 className="mt-1 text-2xl font-semibold">เข้าสู่ระบบ</h1>
        <p className="mt-2 text-sm font-light leading-6 text-[var(--bar-muted)]">ลงชื่อเข้าใช้เพื่อจัดการเอกสารคำสั่งแต่งตั้ง</p>
      </div>
      <form method="post" action="/backend/api/v1/auth/login" onSubmit={submit} className="space-y-5 px-7 py-7 sm:px-10 sm:py-9">
        <label className="block text-sm font-medium text-[var(--ink)]">อีเมล
          <input autoComplete="username" type="email" name="email" required maxLength={254} value={email} onChange={(event) => setEmail(event.target.value)} className="focus-ring mt-2 h-12 w-full rounded-lg border border-[var(--line)] bg-white px-3.5 text-base font-normal" />
        </label>
        <label className="block text-sm font-medium text-[var(--ink)]">รหัสผ่าน
          <input autoComplete="current-password" type="password" name="password" required maxLength={1024} value={password} onChange={(event) => setPassword(event.target.value)} className="focus-ring mt-2 h-12 w-full rounded-lg border border-[var(--line)] bg-white px-3.5 text-base font-normal" />
        </label>
        {message && <p role="alert" className="rounded-lg bg-[var(--danger-soft)] px-3.5 py-3 text-sm text-[var(--danger)]">{message}</p>}
        <button type="submit" disabled={pending} className="focus-ring flex h-12 w-full items-center justify-center rounded-lg bg-[var(--accent)] px-4 text-sm font-semibold text-white transition hover:brightness-95 disabled:cursor-wait disabled:opacity-70">
          {pending ? "กำลังเข้าสู่ระบบ..." : "เข้าสู่ระบบ"}
        </button>
      </form>
    </section>
  </main>;
}
