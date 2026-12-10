import { lazy, Suspense, type ReactNode } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { Loader2 } from "lucide-react";
import AppLayout from "./components/layout/AppLayout";

// 页面级按需加载：首屏只拉 shell + 当前页，别把 Kafka/ZK/Terminal
// 这些低频页和 11MB 的编辑器内核一起塞进首屏 chunk。
const LoginPage = lazy(() => import("./pages/Login"));
const ConnectionPage = lazy(() => import("./pages/Connection"));
const ConnectionEditPage = lazy(() => import("./pages/Connection/Edit"));
const SqlWorkbenchPage = lazy(() => import("./pages/SqlWorkbench"));
const DesignPage = lazy(() => import("./pages/SqlWorkbench/DesignPage"));
const RedisPage = lazy(() => import("./pages/Redis"));
const MongoPage = lazy(() => import("./pages/Mongo"));
const ElasticsearchPage = lazy(() => import("./pages/Elasticsearch"));
const KafkaPage = lazy(() => import("./pages/Kafka"));
const RabbitMQPage = lazy(() => import("./pages/RabbitMQ"));
const ZookeeperPage = lazy(() => import("./pages/Zookeeper"));
const TerminalPage = lazy(() => import("./pages/Terminal"));
const SettingsPage = lazy(() => import("./pages/Settings"));

function PageFallback() {
  return (
    <div className="flex h-full items-center justify-center gap-2 text-sm text-content-faint">
      <Loader2 className="h-4 w-4 animate-spin" />
      加载中…
    </div>
  );
}

/** Suspense 边界放在 Outlet 里，切换页面时外壳（侧栏/顶栏）不闪 */
const page = (el: ReactNode) => <Suspense fallback={<PageFallback />}>{el}</Suspense>;

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={page(<LoginPage />)} />
      <Route element={<AppLayout />}>
        <Route index element={<Navigate to="/connections" replace />} />
        <Route path="/connections" element={page(<ConnectionPage />)} />
        <Route path="/connections/new" element={page(<ConnectionEditPage />)} />
        <Route path="/connections/:id/edit" element={page(<ConnectionEditPage />)} />
        <Route path="/sql/:connId" element={page(<SqlWorkbenchPage />)} />
        <Route path="/sql/:connId/design" element={page(<DesignPage />)} />
        <Route path="/redis/:connId" element={page(<RedisPage />)} />
        <Route path="/mongo/:connId" element={page(<MongoPage />)} />
        <Route path="/es/:connId" element={page(<ElasticsearchPage />)} />
        <Route path="/kafka/:connId" element={page(<KafkaPage />)} />
        <Route path="/rabbitmq/:connId" element={page(<RabbitMQPage />)} />
        <Route path="/zk/:connId" element={page(<ZookeeperPage />)} />
        <Route path="/terminal/:connId" element={page(<TerminalPage />)} />
        <Route path="/settings" element={page(<SettingsPage />)} />
      </Route>
    </Routes>
  );
}