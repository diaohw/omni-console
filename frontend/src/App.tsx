import { Navigate, Route, Routes } from "react-router-dom";
import AppLayout from "./components/layout/AppLayout";
import LoginPage from "./pages/Login";
import ConnectionPage from "./pages/Connection";
import ConnectionEditPage from "./pages/Connection/Edit";
import SqlWorkbenchPage from "./pages/SqlWorkbench";
import DesignPage from "./pages/SqlWorkbench/DesignPage";
import RedisPage from "./pages/Redis";
import MongoPage from "./pages/Mongo";
import ElasticsearchPage from "./pages/Elasticsearch";
import KafkaPage from "./pages/Kafka";
import RabbitMQPage from "./pages/RabbitMQ";
import ZookeeperPage from "./pages/Zookeeper";
import TerminalPage from "./pages/Terminal";
import SettingsPage from "./pages/Settings";

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<AppLayout />}>
        <Route index element={<Navigate to="/connections" replace />} />
        <Route path="/connections" element={<ConnectionPage />} />
        <Route path="/connections/new" element={<ConnectionEditPage />} />
        <Route path="/connections/:id/edit" element={<ConnectionEditPage />} />
        <Route path="/sql/:connId" element={<SqlWorkbenchPage />} />
        <Route path="/sql/:connId/design" element={<DesignPage />} />
        <Route path="/redis/:connId" element={<RedisPage />} />
        <Route path="/mongo/:connId" element={<MongoPage />} />
        <Route path="/es/:connId" element={<ElasticsearchPage />} />
        <Route path="/kafka/:connId" element={<KafkaPage />} />
        <Route path="/rabbitmq/:connId" element={<RabbitMQPage />} />
        <Route path="/zk/:connId" element={<ZookeeperPage />} />
        <Route path="/terminal/:connId" element={<TerminalPage />} />
        <Route path="/settings" element={<SettingsPage />} />
      </Route>
    </Routes>
  );
}
