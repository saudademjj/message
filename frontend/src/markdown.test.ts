const { sanitizeMock } = vi.hoisted(() => ({
  sanitizeMock: vi.fn((html: string) =>
    html
      .replace(/<script[\s\S]*?<\/script>/gi, '')
      .replace(/javascript:/gi, ''),
  ),
}));

vi.mock('dompurify', () => ({
  default: {
    sanitize: sanitizeMock,
  },
}));

import { clearMarkdownCache, renderMarkdownSafe } from './markdown';

describe('renderMarkdownSafe', () => {
  beforeEach(() => {
    clearMarkdownCache();
    sanitizeMock.mockClear();
  });

  it('sanitizes script and javascript protocols', () => {
    const html = renderMarkdownSafe('[x](javascript:alert(1))<script>alert(1)</script>');

    expect(sanitizeMock).toHaveBeenCalledTimes(1);
    expect(html.toLowerCase()).not.toContain('<script');
    expect(html.toLowerCase()).not.toContain('javascript:');
  });

  it('preserves emoji in rendered output', () => {
    const html = renderMarkdownSafe('hello 😀 world');
    expect(html).toContain('hello');
    expect(html).toContain('world');
    expect(html).toContain('😀');
  });

  it('uses cache for identical markdown input', () => {
    const input = '```ts\nconst n = 1\n```';
    const first = renderMarkdownSafe(input);
    const second = renderMarkdownSafe(input);

    expect(first).toBe(second);
    expect(sanitizeMock).toHaveBeenCalledTimes(1);
  });

  it('renders external markdown images as links instead of auto-loading <img> tags', () => {
    const html = renderMarkdownSafe('![tracker](https://evil.example/pixel.png)');
    expect(html.toLowerCase()).not.toContain('<img');
    expect(html).toContain('<a ');
    expect(html).toContain('https://evil.example/pixel.png');
    expect(html).toContain('[图片: tracker]');
  });

  it('does not corrupt HTML entities when highlighting search queries', () => {
    const html = renderMarkdownSafe('Tom & Jerry amp', 'amp');
    expect(html).toContain('&amp;');
    expect(html).not.toContain('&<mark');
    expect(html).toContain('<mark class="search-highlight">amp</mark>');
  });
});
