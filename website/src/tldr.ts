const sources = import.meta.glob<string>('../../tldr/pages/linux/gdac*.md', {
  query: '?raw',
  import: 'default',
  eager: true,
});

export const pages = Object.entries(sources).map(([path, content]) => ({
  file: path.split('/').at(-1)!,
  title: content.split('\n', 1)[0].slice(2),
  content,
})).sort((a, b) => a.title.localeCompare(b.title, 'en'));
