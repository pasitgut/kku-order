const errorMessages: Record<string, string> = {
  cancelled: "ยกเลิกการเข้าสู่ระบบด้วยบัญชี Google แล้ว กรุณาลองใหม่อีกครั้ง",
  domain_not_allowed: "บัญชี Google นี้ไม่ได้รับอนุญาตให้เข้าใช้งานระบบ กรุณาใช้บัญชีที่ได้รับสิทธิ์",
  unverified_email: "อีเมลของบัญชี Google นี้ยังไม่ได้รับการยืนยัน ไม่สามารถเข้าสู่ระบบได้",
  invalid_state: "คำขอเข้าสู่ระบบหมดอายุหรือไม่ถูกต้อง กรุณากดเข้าสู่ระบบใหม่อีกครั้ง",
  not_configured: "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google บนเซิร์ฟเวอร์ กรุณาติดต่อผู้ดูแลระบบ",
  oauth_failed: "ไม่สามารถเข้าสู่ระบบด้วยบัญชี Google ได้ กรุณาลองใหม่อีกครั้ง",
};

export function googleAuthErrorMessage(code?: string | null): string {
  const normalized = (code ?? "").trim();
  if (!normalized) return "";
  return errorMessages[normalized] ?? errorMessages.oauth_failed;
}
