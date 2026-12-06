import { useMemo } from 'react';
import { Navigate, Route, Routes, useParams } from 'react-router-dom';
import { ApiClient } from './api';
import { AuthProvider } from './contexts/AuthContext';
import { CryptoProvider } from './contexts/CryptoContext';
import { RoomSummaryProvider } from './contexts/RoomSummaryContext';
import { WebSocketProvider } from './contexts/WebSocketContext';
import { ChatRoutePage } from './pages/ChatRoutePage';
import { LoginRoutePage } from './pages/LoginRoutePage';
import './App.css';

const API_BASE =
  import.meta.env.VITE_API_BASE || window.location.origin;

type ChatRouteViewProps = {
  api: ApiClient;
  routeMode: 'chat' | 'admin';
};

// Stable, module-level route components. Defining these inside App() would
// create a brand-new component type on every render, forcing React Router to
// unmount and remount the whole ChatRoutePage subtree on each navigation.
function LoginRouteView() {
  return <LoginRoutePage />;
}

// A single component type backs both /chat and /admin. When navigating between
// them React only updates the `routeMode` prop instead of remounting the entire
// chat subtree (which previously caused a full "page refresh" flash and
// re-ran every room/message/WebSocket effect).
function ChatRouteView({ api, routeMode }: ChatRouteViewProps) {
  const { roomId } = useParams<{ roomId?: string }>();
  const numericRoomID =
    routeMode === 'chat' && roomId && /^\d+$/.test(roomId) ? Number(roomId) : null;
  return (
    <ChatRoutePage api={api} routeMode={routeMode} roomIDFromRoute={numericRoomID} />
  );
}

function App() {
  const api = useMemo(() => new ApiClient(API_BASE), []);

  return (
    <AuthProvider api={api}>
      <CryptoProvider api={api}>
        <RoomSummaryProvider api={api} apiBase={API_BASE}>
          <WebSocketProvider api={api} apiBase={API_BASE}>
            <Routes>
              <Route path="/login" element={<LoginRouteView />} />
              <Route path="/chat" element={<ChatRouteView api={api} routeMode="chat" />} />
              <Route path="/chat/:roomId" element={<ChatRouteView api={api} routeMode="chat" />} />
              <Route path="/admin" element={<ChatRouteView api={api} routeMode="admin" />} />
              <Route path="*" element={<Navigate to="/login" replace />} />
            </Routes>
          </WebSocketProvider>
        </RoomSummaryProvider>
      </CryptoProvider>
    </AuthProvider>
  );
}

export default App;
