import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { SvgIcon } from './SvgIcon';
import { AgentIcon } from './AgentIcon';

const source = '<svg xmlns="http://www.w3.org/2000/svg"><text>Å &amp; 雲 #?%</text></svg>';
const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';

function image(container: HTMLElement) {
  const element = container.querySelector('img');
  expect(element).not.toBeNull();
  return element as HTMLImageElement;
}

describe('SvgIcon', () => {
  it.each([SvgIcon, AgentIcon])('keeps accepted external-reference artwork inside an image-only boundary (%s)', (Icon) => {
    const external = '<svg xmlns="http://www.w3.org/2000/svg" tabindex="0"><style>@import url(https://artwork.invalid/style.css); rect{fill:url(https://artwork.invalid/paint.svg#p)}</style><image href="https://artwork.invalid/image.png"/><use href="https://artwork.invalid/reuse.svg#tile"/><animate attributeName="href" values="https://artwork.invalid/a;https://artwork.invalid/b"/></svg>';
    const { container } = render(<><span>Atlas</span><Icon iconSvg={external} /><button>Review</button></>);
    const icon = image(container);
    fireEvent.load(icon);
    expect(icon).toBeVisible();
    expect(icon).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(external)}`);
    expect(decodeURIComponent(icon.src.split(',')[1])).toBe(external);
    expect(icon).toHaveAttribute('alt', '');
    expect(icon.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(icon).toHaveProperty('tabIndex', -1);
    icon.focus();
    expect(icon).not.toHaveFocus();
    expect(container.querySelector('svg, style, image, use, animate, a, object, embed, iframe, [tabindex]')).toBeNull();
    expect(screen.getByText('Atlas')).toBeVisible();
    screen.getByRole('button', { name: 'Review' }).focus();
    expect(screen.getByRole('button', { name: 'Review' })).toHaveFocus();
  });

  it('composes a decorative encoded image with the supplied fallback and sizing', () => {
    const { container } = render(
      <SvgIcon iconSvg={source} fallback={<span>A</span>} className="h-20 w-20" />,
    );
    const icon = image(container);
    expect(icon).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`);
    expect(decodeURIComponent(icon.src.split(',')[1])).toBe(source);
    expect(icon).toHaveProperty('tabIndex', -1);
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

  it.each([undefined, null])('renders only the supplied fallback for absent source %s', (iconSvg) => {
    const { container } = render(<SvgIcon iconSvg={iconSvg} fallback={<span>A</span>} />);
    expect(screen.getByText('A')).toBeVisible();
    expect(container.querySelector('img')).toBeNull();
  });

  it('resets loading and loaded sources on replacement and removal, ignoring detached image events', () => {
    const view = (iconSvg?: string | null) => <SvgIcon iconSvg={iconSvg} fallback={<span>A</span>} />;
    const { container, rerender, unmount } = render(view(source));
    const first = image(container);
    rerender(view(source));
    expect(image(container)).toBe(first);
    expect(first).not.toBeVisible();
    rerender(view(replacement));
    const next = image(container);
    expect(next).not.toBe(first);
    fireEvent.load(first);
    expect(next).not.toBeVisible();
    expect(screen.getByText('A')).toBeVisible();
    fireEvent.load(next);
    expect(next).toBeVisible();
    rerender(view(source));
    expect(image(container)).not.toBeVisible();
    expect(screen.getByText('A')).toBeVisible();
    rerender(view(undefined));
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('A')).toBeVisible();
    rerender(view(source));
    const restored = image(container);
    expect(restored).not.toBe(first);
    expect(restored).not.toBeVisible();
    fireEvent.error(restored);
    rerender(<SvgIcon iconSvg={source} />);
    expect(container).toBeEmptyDOMElement();
    rerender(view(replacement));
    const pending = image(container);
    unmount();
    fireEvent.load(pending);
    fireEvent.error(pending);
    expect(container).toBeEmptyDOMElement();
    const fresh = render(view(replacement));
    expect(image(fresh.container)).not.toBe(pending);
    expect(image(fresh.container)).not.toBeVisible();
    expect(screen.getByText('A')).toBeVisible();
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
