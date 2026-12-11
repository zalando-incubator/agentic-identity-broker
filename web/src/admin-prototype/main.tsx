import React from 'react';
import ReactDOM from 'react-dom/client';
import {
  HashRouter,
  Navigate,
  Route,
  Routes,
  useLocation,
} from 'react-router-dom';
import CapabilityCataloguePage from './CapabilityCataloguePage';
import CapabilityGroupEditorPage from './CapabilityGroupEditorPage';
import PermissionSetEditorPage from './PermissionSetEditorPage';
import PermissionSetsPage from './PermissionSetsPage';
import '../styles/index.css';
import './prototype.css';

function RemountOnNavigate({ children }: { children: React.ReactNode }) {
  const location = useLocation();
  return (
    <React.Fragment key={location.pathname + location.search}>
      {children}
    </React.Fragment>
  );
}

const rootElement = document.getElementById('root');
if (!rootElement) {
  throw new Error('Failed to find the root element');
}

ReactDOM.createRoot(rootElement).render(
  <React.StrictMode>
    <HashRouter>
      <Routes>
        <Route path="/" element={<Navigate to="/permission-sets" replace />} />
        <Route path="/permission-sets" element={<PermissionSetsPage />} />
        <Route
          path="/permission-sets/:id"
          element={
            <RemountOnNavigate>
              <PermissionSetEditorPage />
            </RemountOnNavigate>
          }
        />
        <Route
          path="/capability-groups"
          element={<CapabilityCataloguePage />}
        />
        <Route
          path="/capability-groups/:id"
          element={
            <RemountOnNavigate>
              <CapabilityGroupEditorPage />
            </RemountOnNavigate>
          }
        />
      </Routes>
    </HashRouter>
  </React.StrictMode>,
);
