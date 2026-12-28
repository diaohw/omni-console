import { lazy, Suspense, type ReactNode } from "react";
import { Navigate, type RouteObject } from "react-router-dom";
import { Loader2 } from "lucide-react";

// 页面级按需加载：首屏只拉 shell + 当前页，别把 Kafka/ZK/Terminal
// 这些低频页和 11MB 的编辑器内核一起塞进首屏 chunk。
const ConnectionPage = lazy(() => import("./pages/Connection"));
const ConnectionEditPage = lazy(() => import("./pages/Connection/Edit"));
const SqlWorkbenchPage = lazy(() => import("./pages/SqlWorkbench"));
const DesignPage = lazy(() => import("./pages/SqlWorkbench/DesignPage"));
const ErDiagramPage = lazy(() => import("./pages/SqlWorkbench/ErDiagram"));
const RedisPage = lazy(() => import("./pages/Redis"));
const MongoPage = lazy(() => import("./pages/Mongo"));
const ElasticsearchPage = lazy(() => import("./pages/Elasticsearch"));
const InfluxDBPage = lazy(() => import("./pages/InfluxDB"));
const KafkaPage = lazy(() => import("./pages/Kafka"));
const RabbitMQPage = lazy(() => import("./pages/RabbitMQ"));
const RocketMQPage = lazy(() => import("./pages/RocketMQ"));
const MQTTPage = lazy(() => import("./pages/MQTT"));
const ZookeeperPage = lazy(() => import("./pages/Zookeeper"));
const TerminalPage = lazy(() => import("./pages/Terminal"));
const SettingsPage = lazy(() => import("./pages/Settings"));
const NotFoundPage = lazy(() => import("./pages/NotFound"));

function PageFallback() {
  return (
    <div className="flex h-full items-center justify-center gap-2 text-sm text-content-faint">
      <Loader2 className="h-4 w-4 animate-spin" />
      加载中…
    </div>
  );
}

/** Suspense 边界放在页面层，切换页面时外壳（侧栏/顶栏）不闪 */
export const page = (el: ReactNode) => <Suspense fallback={<PageFallback />}>{el}</Suspense>;

/**
 * AppLayout 下的页面路由表。
 * 单独抽出来是为了让标签栏能按任意标签路径渲染页面（KeepAlive 缓存），
 * 而不依赖当前的 <Outlet />。
 */
export const pageRoutes: RouteObject[] = [
  { index: true, element: <Navigate to="/connections" replace /> },
  { path: "/connections", element: page(<ConnectionPage />) },
  { path: "/connections/new", element: page(<ConnectionEditPage />) },
  { path: "/connections/:id/edit", element: page(<ConnectionEditPage />) },
  { path: "/sql/:connId", element: page(<SqlWorkbenchPage />) },
  { path: "/sql/:connId/design", element: page(<DesignPage />) },
  { path: "/sql/:connId/er", element: page(<ErDiagramPage />) },
  { path: "/redis/:connId", element: page(<RedisPage />) },
  { path: "/mongo/:connId", element: page(<MongoPage />) },
  { path: "/es/:connId", element: page(<ElasticsearchPage />) },
  { path: "/influxdb/:connId", element: page(<InfluxDBPage />) },
  { path: "/kafka/:connId", element: page(<KafkaPage />) },
  { path: "/rabbitmq/:connId", element: page(<RabbitMQPage />) },
  { path: "/rocketmq/:connId", element: page(<RocketMQPage />) },
  { path: "/mqtt/:connId", element: page(<MQTTPage />) },
  { path: "/zk/:connId", element: page(<ZookeeperPage />) },
  { path: "/terminal/:connId", element: page(<TerminalPage />) },
  { path: "/settings", element: page(<SettingsPage />) },
  // 兜底：未知路径要有可读的 404 页与返回入口，不能渲染空白页
  { path: "*", element: page(<NotFoundPage />) },
];
