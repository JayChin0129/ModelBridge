const React = require('react');

module.exports = function Settings({ language = 'en', dark = false }) {
  const title = language === 'zh' ? '用户设置' : 'Settings';
  return React.createElement('section', {
    lang: language,
    'data-theme': dark ? 'dark' : 'light',
    style: { backgroundColor: dark ? '#172033' : '#ffffff', color: dark ? '#ffffff' : '#172033' }
  }, React.createElement('h1', null, title));
};
