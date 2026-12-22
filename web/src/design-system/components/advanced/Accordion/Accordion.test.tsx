import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Accordion } from './Accordion';

const items = [{ id: 'details', title: 'Details', content: <p>Panel content</p> }];

describe('Accordion', () => {
  it('announces an item opened by defaultOpen as expanded and closes it on click', async () => {
    const user = userEvent.setup();
    render(<Accordion items={items} defaultOpen="details" />);
    const button = screen.getByRole('button', { name: 'Details' });
    expect(button).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Panel content')).toBeVisible();

    await user.click(button);
    expect(button).toHaveAttribute('aria-expanded', 'false');
    await waitFor(() => expect(screen.queryByText('Panel content')).not.toBeInTheDocument());
  });

  it('starts collapsed without defaultOpen', () => {
    render(<Accordion items={items} />);
    expect(screen.getByRole('button', { name: 'Details' })).toHaveAttribute('aria-expanded', 'false');
  });
});
