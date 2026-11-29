import Image from "next/image";
import { FileText, FolderOpen, LockSimple } from "@phosphor-icons/react/dist/ssr";
import { googleAuthErrorMessage } from "@/lib/auth-errors";
import { GoogleSignInButton } from "./google-sign-in-button";
import styles from "./login.module.css";

async function isGoogleTestLoginMode() {
  try {
    const response = await fetch(new URL("/api/v1/auth/session", process.env.BACKEND_INTERNAL_URL ?? "http://localhost:8080"), {
      cache: "no-store",
      signal: AbortSignal.timeout(1500),
    });
    const body = (await response.json()) as { testMode?: boolean };
    return Boolean(body.testMode);
  } catch {
    return false;
  }
}

export default async function LoginPage({
  searchParams,
}: {
  searchParams: Promise<{ error?: string | string[] }>;
}) {
  const [params, testMode] = await Promise.all([searchParams, isGoogleTestLoginMode()]);
  const errorCode = Array.isArray(params.error) ? params.error[0] : params.error;
  const errorMessage = googleAuthErrorMessage(errorCode);

  return (
    <main className={styles.page}>
      <header className={styles.masthead}>
        <div className={styles.mastheadInner}>
          <Image src="/brand/college-of-computing.png" alt="" width={305} height={89} priority className={styles.logo} />
          <div className={styles.institution}>
            <p>วิทยาลัยการคอมพิวเตอร์</p>
            <p>มหาวิทยาลัยขอนแก่น</p>
          </div>
        </div>
      </header>
      <div className={styles.layout}>
        <div className={styles.intro}>
          <p className={styles.product}>DocFlow</p>
          <p className={styles.title}>
            ระบบจัดการ
            <br />
            คำสั่งแต่งตั้ง
          </p>
          <p className={styles.description}>จัดเก็บ ตรวจสอบ และค้นหาเอกสารคำสั่งแต่งตั้ง</p>
          <div className={styles.illustration} aria-hidden="true">
            <div className={styles.backSheet} />
            <div className={styles.sheet}>
              <FileText size={31} weight="duotone" />
              <span className={styles.documentLines} />
            </div>
            <div className={styles.folder}>
              <FolderOpen size={29} weight="duotone" />
            </div>
          </div>
        </div>
        <section aria-labelledby="login-title" className={styles.card}>
          <div className={styles.cardHeader}>
            <span className={styles.lock} aria-hidden="true">
              <LockSimple size={22} />
            </span>
            <h1 id="login-title" className="mt-4 text-2xl font-semibold text-[var(--navy)]">
              เข้าสู่ระบบ
            </h1>
            <p className="mt-2 text-sm leading-6 text-[var(--muted)]">
              สำหรับบุคลากรที่ได้รับสิทธิ์ใช้งานระบบของวิทยาลัย
            </p>
          </div>
          {errorMessage && (
            <p role="alert" className="mb-5 rounded-lg bg-[var(--danger-soft)] px-3.5 py-3 text-sm leading-6 text-[var(--danger)]">
              {errorMessage}
            </p>
          )}
          <GoogleSignInButton testMode={testMode} />
          <p className={styles.cardFootnote}>
            ระบบจะนำไปยังหน้ายืนยันตัวตนของ Google เพื่อเลือกบัญชีผู้ใช้งาน หากติดปัญหาการเข้าใช้งาน กรุณาติดต่อผู้ดูแลระบบของวิทยาลัย
          </p>
        </section>
      </div>
    </main>
  );
}
