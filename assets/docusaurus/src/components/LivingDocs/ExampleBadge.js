import React from 'react';
import clsx from 'clsx';

import styles from './styles.module.css';

const KINDS = {
  e2e: {label: 'e2e test', hint: 'An end-to-end acceptance scenario runs the broker and checks this through its public interfaces.'},
  integration: {label: 'integration test', hint: 'An integration test checks this on several parts of the broker together, below the acceptance suites.'},
  unit: {label: 'unit test', hint: 'A unit test checks this on one part of the code. No acceptance scenario covers it.'},
};
const UNKNOWN_KIND = {label: 'test', hint: 'A test is bound to this example.'};

const VERDICTS = {
  passed: {mark: '✓', suffix: '', tone: 'passed', hint: 'It passed in the last check.'},
  'not run': {mark: '○', suffix: ' · not run', tone: 'neutral', hint: 'It did not run in the last check.'},
  stale: {mark: '✗', suffix: ' · out of date', tone: 'failed', hint: 'This page shows an exchange that the test did not perform.'},
  failed: {mark: '✗', suffix: ' · failing', tone: 'failed', hint: 'It failed in the last check.'},
};
const UNCHECKED = {mark: '', suffix: '', tone: 'neutral', hint: ''};

export default function ExampleBadge({example, verdict, href, test, className}) {
  const unbound = verdict === 'unbound' || (!href && !verdict);
  const kind = KINDS[test] ?? UNKNOWN_KIND;
  const state = VERDICTS[verdict] ?? UNCHECKED;
  const label = unbound ? '? no test' : `${state.mark} ${kind.label}${state.suffix}`.trim();
  const title = unbound
    ? `No test is bound to this example. (${example})`
    : `${kind.hint} ${state.hint} (${example})`.replace('  ', ' ');
  const classes = clsx(styles.badge, styles[unbound ? 'failed' : state.tone], test && test !== 'e2e' && styles.belowAcceptance, className);
  if (!href) {
    return (
      <span className={classes} title={title}>
        {label}
      </span>
    );
  }
  return (
    <a className={classes} href={href} title={title} target="_blank" rel="noopener noreferrer">
      {label}
    </a>
  );
}
