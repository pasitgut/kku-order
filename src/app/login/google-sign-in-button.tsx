"use client";

import { useState } from "react";
import styles from "./login.module.css";

export function GoogleSignInButton({ testMode = false }: { testMode?: boolean }) {
  const [pending, setPending] = useState(false);

  const handleClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
    if (pending) {
      event.preventDefault();
      return;
    }
    setPending(true);
  };

  return (
    <div className="space-y-3">
      <a
        href="/backend/api/v1/auth/google/login"
        aria-busy={pending}
        onClick={handleClick}
        className={`focus-ring ${styles.googleButton}${pending ? ` ${styles.googleButtonPending}` : ""}`}
      >
        <svg width={20} height={20} viewBox="0 0 24 24" aria-hidden="true" className="shrink-0">
          <path
            fill="#4285F4"
            d="M23.745 12.27c0-.7-.06-1.4-.19-2.07H12v4.51h6.6c-.29 1.52-1.14 2.82-2.4 3.68v3.05h3.88c2.27-2.09 3.665-5.17 3.665-9.17Z"
          />
          <path
            fill="#34A853"
            d="M12 24c3.3 0 6.08-1.09 8.1-2.96l-3.88-3.05c-1.09.73-2.48 1.16-4.22 1.16-3.24 0-5.99-2.19-6.97-5.14H1.02v3.14C3.03 21.14 7.21 24 12 24Z"
          />
          <path
            fill="#FBBC05"
            d="M5.03 14.01A7.18 7.18 0 0 1 4.65 12c0-.7.13-1.37.38-2.01V6.85H1.02A11.98 11.98 0 0 0 0 12c0 1.93.46 3.76 1.02 5.15l4.01-3.14Z"
          />
          <path
            fill="#EA4335"
            d="M12 4.85c1.8 0 3.41.62 4.68 1.83l3.51-3.51C18.07 1.19 15.3 0 12 0 7.21 0 3.03 2.86 1.02 6.85l4.01 3.14c.98-2.95 3.73-5.14 6.97-5.14Z"
          />
        </svg>
        <span>{pending ? "กำลังเข้าสู่ระบบ..." : "เข้าสู่ระบบด้วย Google"}</span>
      </a>
      {testMode && (
        <a
          href="/backend/api/v1/auth/google/login"
          aria-busy={pending}
          onClick={handleClick}
          className={`focus-ring ${styles.testLoginButton}${pending ? ` ${styles.googleButtonPending}` : ""}`}
        >
          {pending ? "กำลังเข้าสู่ระบบโหมดทดสอบ..." : "เข้าสู่ระบบสำหรับทดสอบ (ยังไม่ตั้งค่า Google)"}
        </a>
      )}
    </div>
  );
}
