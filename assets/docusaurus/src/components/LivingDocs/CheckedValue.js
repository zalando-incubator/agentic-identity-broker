import React from 'react';
import clsx from 'clsx';

import styles from './styles.module.css';

const KINDS = {e2e: 'an end-to-end test', integration: 'an integration test', unit: 'a unit test'};

const VERDICTS = {
  passed: {tone: 'valuePassed', hint: (kind) => `Checked: ${kind} produced this value in the last check.`},
  'not run': {tone: 'valueNeutral', hint: (kind) => `Not checked: ${kind} is bound to this value but did not run in the last check.`},
  stale: {tone: 'valueFailed', hint: () => 'Out of date: the test produced a different value in the last check.'},
  failed: {tone: 'valueFailed', hint: (kind) => `Failing: ${kind} bound to this value failed in the last check.`},
  unbound: {tone: 'valueFailed', hint: () => 'No test is bound to this value.'},
};
const UNCHECKED = {tone: 'valueNeutral', hint: () => 'This value is compared with a test when the page is checked.'};

export default function CheckedValue({example, verdict, href, test, expression, children}) {
  const state = VERDICTS[verdict] ?? UNCHECKED;
  const title = `${state.hint(KINDS[test] ?? 'a test')} ${expression} (${example})`;
  const classes = clsx(styles.value, styles[state.tone]);
  if (!href) {
    return (
      <span className={classes} title={title}>
        {children}
      </span>
    );
  }
  return (
    <a className={classes} href={href} title={title} target="_blank" rel="noopener noreferrer">
      {children}
    </a>
  );
}
