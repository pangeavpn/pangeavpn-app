// Go-backed stand-in for src/renderer/accountNumber.ts (daemon/internal/clientkit/view/account_number.go).
import { goPure } from "../../goBridge.ts";

export function normalizeAccountNumber(value: string): string {
  return goPure("renderer/accountNumber.normalizeAccountNumber", value);
}

export function formatSignInCodeInput(value: string): string {
  return goPure("renderer/accountNumber.formatSignInCodeInput", value);
}

export function formatAccountNumberInput(value: string): string {
  return goPure("renderer/accountNumber.formatAccountNumberInput", value);
}
