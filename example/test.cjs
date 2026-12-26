const { test } = require('node:test');
const assert = require('node:assert/strict');
const React = require('react');
const { renderToStaticMarkup } = require('react-dom/server');
const Settings = require('./Settings.cjs');
const render = props => renderToStaticMarkup(React.createElement(Settings, props));

test('English light defaults', () => {
  const html = render({});
  assert.match(html, /<h1>Settings<\/h1>/);
  assert.match(html, /data-theme="light"/);
});
test('Chinese dark mode', () => {
  const html = render({language: 'zh', dark: true});
  assert.match(html, /用户设置/);
  assert.match(html, /data-theme="dark"/);
  assert.match(html, /background-color:#172033/);
});
