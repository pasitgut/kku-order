import { test } from "node:test";
import assert from "node:assert/strict";
import { googleAuthErrorMessage } from "./auth-errors.ts";

test("googleAuthErrorMessage maps known error codes to Thai messages", () => {
  assert.equal(googleAuthErrorMessage("cancelled"), "ยกเลิกการเข้าสู่ระบบด้วยบัญชี Google แล้ว กรุณาลองใหม่อีกครั้ง");
  assert.equal(googleAuthErrorMessage("domain_not_allowed"), "บัญชี Google นี้ไม่ได้รับอนุญาตให้เข้าใช้งานระบบ กรุณาใช้บัญชีที่ได้รับสิทธิ์");
  assert.equal(googleAuthErrorMessage("unverified_email"), "อีเมลของบัญชี Google นี้ยังไม่ได้รับการยืนยัน ไม่สามารถเข้าสู่ระบบได้");
  assert.equal(googleAuthErrorMessage("invalid_state"), "คำขอเข้าสู่ระบบหมดอายุหรือไม่ถูกต้อง กรุณากดเข้าสู่ระบบใหม่อีกครั้ง");
  assert.equal(googleAuthErrorMessage("not_configured"), "ยังไม่ได้ตั้งค่าระบบเข้าสู่ระบบด้วย Google บนเซิร์ฟเวอร์ กรุณาติดต่อผู้ดูแลระบบ");
  assert.equal(googleAuthErrorMessage("oauth_failed"), "ไม่สามารถเข้าสู่ระบบด้วยบัญชี Google ได้ กรุณาลองใหม่อีกครั้ง");
});

test("googleAuthErrorMessage handles empty and unknown codes safely", () => {
  assert.equal(googleAuthErrorMessage(undefined), "");
  assert.equal(googleAuthErrorMessage(null), "");
  assert.equal(googleAuthErrorMessage("   "), "");
  assert.equal(googleAuthErrorMessage("unexpected_code"), "ไม่สามารถเข้าสู่ระบบด้วยบัญชี Google ได้ กรุณาลองใหม่อีกครั้ง");
});
