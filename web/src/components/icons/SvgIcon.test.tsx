import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { SvgIcon } from './SvgIcon';

const source = '<svg xmlns="http://www.w3.org/2000/svg"><text>Å &amp; 雲 #?%</text></svg>';
const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';

function image(container: HTMLElement) {
  const element = container.querySelector('img');
  expect(element).not.toBeNull();
  return element as HTMLImageElement;
}

describe('SvgIcon', () => {
  it('composes a decorative encoded image with the supplied fallback and sizing', () => {
    const { container } = render(
      <SvgIcon iconSvg={source} fallback={<span>A</span>} className="h-20 w-20" />,
    );
    const icon = image(container);
    expect(icon).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`);
    expect(icon).toHaveAttribute('alt', '');
    expect(icon.parentElement).toHaveAttribute('aria-hidden', 'true');
    expect(icon.parentElement).toHaveClass('h-20', 'w-20');
    expect(icon).not.toBeVisible();
    expect(screen.getByText('A')).toBeVisible();
    fireEvent.load(icon);
    expect(icon).toBeVisible();
    expect(screen.queryByText('A')).toBeNull();
    expect(screen.queryByRole('img')).toBeNull();
    expect(container.querySelector('svg, object, embed, iframe')).toBeNull();
  });

  it('retains failed state for the same source and resets on replacement or removal', () => {
    const view = (iconSvg?: string | null) => (
      <SvgIcon iconSvg={iconSvg} fallback={<span>A</span>} />
    );
    const { container, rerender } = render(view(source));
    const first = image(container);
    fireEvent.error(first);
    rerender(view(source));
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('A')).toBeVisible();
    rerender(view(replacement));
    const next = image(container);
    expect(next).not.toBe(first);
    expect(next).not.toBeVisible();
    fireEvent.load(next);
    rerender(view(replacement));
    expect(image(container)).toBe(next);
    expect(next).toBeVisible();
    rerender(view(null));
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('A')).toBeVisible();
    rerender(<SvgIcon />);
    expect(container).toBeEmptyDOMElement();
  });
});
