import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { Avatar } from '@design-system/components/primitives/Avatar';
import { AgentIcon } from './AgentIcon';

const source = '<svg xmlns="http://www.w3.org/2000/svg" width="9000" height="1"><text>Å &amp; 雲 #1</text></svg>';

describe('AgentIcon', () => {
  it.each([undefined, null])('preserves the supplied initial fallback for %s', (iconSvg) => {
    render(
      <AgentIcon
        iconSvg={iconSvg}
        fallback={<Avatar initials="R" shape="rounded" size="lg" />}
      />,
    );

    expect(screen.getByText('R').parentElement).toHaveClass('w-12', 'h-12', 'rounded-md');
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });

  it('renders exact source only as a decorative URI-encoded image in the supplied size', () => {
    const { container } = render(
      <AgentIcon
        iconSvg={source}
        className="w-12 h-12"
        fallback={<Avatar initials="R" shape="rounded" size="lg" />}
      />,
    );

    const image = screen.getByAltText('');
    expect(image).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`);
    expect(image.parentElement).toHaveClass('w-12', 'h-12');
    fireEvent.load(image);
    expect(image).toBeVisible();
    expect(image.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(image).toHaveClass('object-contain');
    expect(image).toHaveProperty('tabIndex', -1);
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
    expect(container.querySelector('svg, object, embed, iframe')).toBeNull();
  });
});
