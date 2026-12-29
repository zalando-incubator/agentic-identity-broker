/**
 * ActivityPage - what happened on the account of the signed-in user.
 */

import { AppLayout } from '@components/layout/AppLayout';

export default function ActivityPage() {
  return (
    <AppLayout>
      <div className="mb-8">
        <h1 className="text-3xl font-bold text-trust-deep mb-2">Activity</h1>
        <p className="text-text-secondary">
          What happened on your account, newest first.
        </p>
      </div>
    </AppLayout>
  );
}
