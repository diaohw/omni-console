import { twMerge } from "tailwind-merge";

/** 合并 Tailwind 类名，后写的同类覆盖先写的（组件库与调用方覆盖共存）。 */
export function cn(...inputs: Array<string | false | null | undefined>): string {
  return twMerge(inputs.filter(Boolean).join(" "));
}