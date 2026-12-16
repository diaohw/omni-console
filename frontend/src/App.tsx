import { lazy, useMemo } from "react";
import { useRoutes, type RouteObject } from "react-router-dom";
import AppLayout from "./components/layout/AppLayout";
import { page, pageRoutes } from "./routes";

const LoginPage = lazy(() => import("./pages/Login"));

export default function App() {
  const routes = useMemo<RouteObject[]>(
    () => [
      { path: "/login", element: page(<LoginPage />) },
      { path: "/", element: <AppLayout />, children: pageRoutes },
    ],
    []
  );

  return useRoutes(routes);
}
