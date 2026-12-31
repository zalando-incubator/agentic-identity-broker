/**
 * ActivityPage - what happened on the account of the signed-in user.
 */

import { ActivityTimeline } from '@components/activity/ActivityTimeline';
import { AppLayout } from '@components/layout/AppLayout';
import { useActivityTimeline } from '@hooks/useActivityTimeline';

export default function ActivityPage() {
  const { user, loadOlder, retry, ...state } = useActivityTimeline();

  return (
    <AppLayout userInfo={user}>
      <div className="mb-8">
        <h1 className="text-3xl font-bold text-trust-deep mb-2">Activity</h1>
        <p className="text-text-secondary">
          What happened on your account, newest first.
        </p>
      </div>
      <ActivityTimeline state={state} onLoadOlder={loadOlder} onRetry={retry} />
    </AppLayout>
  );
}
