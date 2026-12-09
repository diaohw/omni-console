import { useEffect } from "react";
import { App } from "antd";
import { bindToast } from "../lib/toast";

/** 把 antd App 上下文里的 message 实例交给 lib/toast，供非组件代码统一弹错误提示。 */
export default function ToastBridge() {
  const { message } = App.useApp();
  useEffect(() => {
    bindToast(message);
  }, [message]);
  return null;
}