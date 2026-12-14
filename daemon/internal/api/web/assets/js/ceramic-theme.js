(function () {
  const CERAMIC_PATHS = {
    // Exact 14 icons from Pack 04 (ui/matte-ceramic/app.js)
    'home': '<path d="M4 10.5L12 4l8 6.5V19a1.75 1.75 0 0 1-1.75 1.75H5.75A1.75 1.75 0 0 1 4 19v-8.5z"/>',
    'folder': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h7A1.75 1.75 0 0 1 20.25 9v8.25A1.75 1.75 0 0 1 18.5 19h-13a1.75 1.75 0 0 1-1.75-1.75V7z"/>',
    'play': '<circle cx="12" cy="12" r="8.25"/><polygon points="10.25 8.75 15.75 12 10.25 15.25" fill="currentColor" stroke="none"/>',
    'star': '<path d="M12 3.75l2.35 4.76 5.25.77-3.8 3.7.9 5.23L12 15.74l-4.7 2.47.9-5.23-3.8-3.7 5.25-.77L12 3.75z"/>',
    'search': '<circle cx="11" cy="11" r="6.5"/><path d="M19.25 19.25l-3.4-3.4"/>',
    'plus': '<path d="M12 5v14M5 12h14"/>',
    'trash-2': '<path d="M5 7h14l-.85 11.25A1.75 1.75 0 0 1 16.4 20H7.6a1.75 1.75 0 0 1-1.75-1.75L5 7zM4 7h16M9.5 7V5.25A1.25 1.25 0 0 1 10.75 4h2.5A1.25 1.25 0 0 1 14.5 5.25V7"/>',
    'share-2': '<path d="M12 14.5V4.5M8.25 8.25L12 4.5l3.75 3.75M5.25 12.5v5A1.75 1.75 0 0 0 7 19.25h10a1.75 1.75 0 0 0 1.75-1.75v-5"/>',
    'copy': '<rect x="9.25" y="9.25" width="10" height="10" rx="2.25"/><path d="M6.25 14.75H5.5A1.75 1.75 0 0 1 3.75 13V5.5A1.75 1.75 0 0 1 5.5 3.75H13A1.75 1.75 0 0 1 14.75 5.5v.75"/>',
    'sliders': '<path d="M4.5 7.5h15M4.5 16.5h15"/><circle cx="15.5" cy="7.5" r="2.25"/><circle cx="8.5" cy="16.5" r="2.25"/>',
    'layers': '<path d="M12 4l8 4.25L12 12.5 4 8.25 12 4zM4.25 12.5L12 16.75l7.75-4.25M4.25 16.25L12 20.5l7.75-4.25"/>',
    'inbox': '<path d="M4 13.5l2-7.5h12l2 7.5v4.75A1.75 1.75 0 0 1 18.25 20H5.75A1.75 1.75 0 0 1 4 18.25V13.5zM4 13.5h4.5l1.5 2h4l1.5-2H20"/>',
    'chevron-down': '<path d="M6 9.5l6 6 6-6"/>',
    'check': '<path d="M5 12.5l4.5 4.5L19 7.5"/>',

    // Custom Matte Ceramic Icons crafted in identical stroke-1.7 soft-cornered geometry
    'chevron-right': '<path d="M9.5 6l6 6-6 6"/>',
    'chevron-up': '<path d="M6 14.5l6-6 6 6"/>',
    'chevrons-up': '<path d="M7 16l5-5 5 5M7 11l5-5 5 5"/>',
    'arrow-left': '<path d="M19 12H5.5M10.5 7l-5 5 5 5"/>',
    'arrow-right': '<path d="M5 12h13.5M13.5 7l5 5-5 5"/>',
    'arrow-up': '<path d="M12 19V5.5M7 10.5l5-5 5 5"/>',
    'arrow-up-right': '<path d="M7 17L17 7M9 7h8v8"/>',
    'x': '<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>',
    'panel-left': '<rect x="3.75" y="4.5" width="16.5" height="15" rx="2.5"/><path d="M9.25 4.5v15"/>',
    'panel-right': '<rect x="3.75" y="4.5" width="16.5" height="15" rx="2.5"/><path d="M14.75 4.5v15"/>',
    'terminal': '<rect x="3.75" y="4.75" width="16.5" height="14.5" rx="2.5"/><path d="M7.5 10l2.75 2.25L7.5 14.5M12.5 14.5h4"/>',
    'terminal-square': '<rect x="3.75" y="4.75" width="16.5" height="14.5" rx="2.5"/><path d="M7.5 10l2.75 2.25L7.5 14.5M12.5 14.5h4"/>',
    'brain': '<path d="M9.5 4.5A3.25 3.25 0 0 0 6.25 7.75v.5A2.75 2.75 0 0 0 4.5 11a2.75 2.75 0 0 0 1.75 2.55v1.2A3.25 3.25 0 0 0 9.5 18h2.5V4.5H9.5z"/><path d="M14.5 4.5A3.25 3.25 0 0 1 17.75 7.75v.5A2.75 2.75 0 0 1 19.5 11a2.75 2.75 0 0 1-1.75 2.55v1.2A3.25 3.25 0 0 1 14.5 18H12V4.5h2.5z"/>',
    'bot': '<rect x="4.5" y="7.5" width="15" height="11.5" rx="3"/><path d="M12 4v3.5M9.25 13h.01M14.75 13h.01M9.5 16h5"/>',
    'sparkles': '<path d="M12 3.75l1.6 4.65 4.65 1.6-4.65 1.6L12 16.25l-1.6-4.65-4.65-1.6 4.65-1.6L12 3.75z"/><path d="M18.25 16l.7 1.8 1.8.7-1.8.7-.7 1.8-.7-1.8-1.8-.7 1.8-.7.7-1.8z"/>',
    'swords': '<path d="M5 19l11-11M13 5h6v6M4.5 14.5l5 5M19 19L8 8M11 5H5v6"/>',
    'shield': '<path d="M12 3.75l7.25 3v5.5c0 4.5-3.1 7.25-7.25 8.5-4.15-1.25-7.25-4-7.25-8.5v-5.5L12 3.75z"/>',
    'shield-check': '<path d="M12 3.75l7.25 3v5.5c0 4.5-3.1 7.25-7.25 8.5-4.15-1.25-7.25-4-7.25-8.5v-5.5L12 3.75z"/><path d="M9 12.25l2 2 4.25-4.25"/>',
    'globe': '<circle cx="12" cy="12" r="8.25"/><path d="M3.75 12h16.5M12 3.75c2.4 2.4 2.4 14.1 0 16.5M12 3.75c-2.4 2.4-2.4 14.1 0 16.5"/>',
    'clock': '<circle cx="12" cy="12" r="8.25"/><path d="M12 7.5V12l3.25 1.85"/>',
    'cpu': '<rect x="6.5" y="6.5" width="11" height="11" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9.5 3.75v2.75M14.5 3.75v2.75M9.5 17.5v2.75M14.5 17.5v2.75M3.75 9.5h2.75M3.75 14.5h2.75M17.5 9.5h2.75M17.5 14.5h2.75"/>',
    'key': '<circle cx="8.25" cy="12" r="3.5"/><path d="M11.75 12h8.5M17.25 12v2.75M20 12v2"/>',
    'palette': '<path d="M12 3.75a8.25 8.25 0 1 0 0 16.5h1.25a2.25 2.25 0 0 0 0-4.5h-.75a1.75 1.75 0 0 1 0-3.5h2.25a4.5 4.5 0 0 0 4.5-4.5c0-2.25-3.25-4-7.25-4z"/><circle cx="8.5" cy="10" r="1"/><circle cx="12" cy="7.75" r="1"/><circle cx="15.5" cy="10" r="1"/>',
    'send': '<path d="M20 4L10.5 13.5M20 4l-6 16-3.5-6.5L4 10 20 4z"/>',
    'square': '<rect x="5.5" y="5.5" width="13" height="13" rx="2.5"/>',
    'refresh-cw': '<path d="M19.25 12a7.25 7.25 0 1 1-2-5M19.25 4.75v3.75h-3.75"/>',
    'rotate-ccw': '<path d="M4.75 12a7.25 7.25 0 1 0 2-5M4.75 4.75v3.75h3.75"/>',
    'rotate-cw': '<path d="M19.25 12a7.25 7.25 0 1 1-2-5M19.25 4.75v3.75h-3.75"/>',
    'save': '<path d="M5.5 4.25h10.75l3.5 3.5v10.75a1.75 1.75 0 0 1-1.75 1.75H5.5a1.75 1.75 0 0 1-1.75-1.75V6A1.75 1.75 0 0 1 5.5 4.25z"/><path d="M8 4.25v4.5h7v-4.5M8 20.25v-6h8v6"/>',
    'settings': '<circle cx="12" cy="12" r="3"/><path d="M12 3.75v2M12 18.25v2M4.75 12h2M17.25 12h2M6.8 6.8l1.4 1.4M15.8 15.8l1.4 1.4M17.2 6.8l-1.4 1.4M8.2 15.8l-1.4 1.4"/>',
    'settings-2': '<path d="M4.5 7.5h15M4.5 16.5h15"/><circle cx="15.5" cy="7.5" r="2.25"/><circle cx="8.5" cy="16.5" r="2.25"/>',
    'users': '<circle cx="9.25" cy="8.5" r="3"/><path d="M3.75 19.25a5.5 5.5 0 0 1 11 0"/><circle cx="16.25" cy="9.25" r="2.25"/><path d="M16.5 14.25a4.25 4.25 0 0 1 3.75 4.25"/>',
    'zap': '<path d="M13 3.75L5.5 13h6l-.5 7.25L18.5 11h-6l.5-7.25z"/>',
    'alert-triangle': '<path d="M12 4.25l8.25 14.5H3.75L12 4.25zM12 10v3.75M12 16.75h.01"/>',
    'alert-circle': '<circle cx="12" cy="12" r="8.25"/><path d="M12 8.25V12.5M12 15.75h.01"/>',
    'check-circle-2': '<circle cx="12" cy="12" r="8.25"/><path d="M8.75 12.25l2.25 2.25 4.5-4.5"/>',
    'message-square': '<path d="M5.5 5h13A1.75 1.75 0 0 1 20.25 6.75v9A1.75 1.75 0 0 1 18.5 17.5H9.5l-4.75 3v-3H5.5A1.75 1.75 0 0 1 3.75 15.75v-9A1.75 1.75 0 0 1 5.5 5z"/>',
    'message-circle': '<path d="M12 4a8 8 0 0 1 6.9 12.05L20 20l-4-1.1A8 8 0 1 1 12 4z"/>',
    'message-square-plus': '<path d="M5.5 5h13A1.75 1.75 0 0 1 20.25 6.75v9A1.75 1.75 0 0 1 18.5 17.5H9.5l-4.75 3v-3H5.5A1.75 1.75 0 0 1 3.75 15.75v-9A1.75 1.75 0 0 1 5.5 5zM12 8.5v5.5M9.25 11.25h5.5"/>',
    'message-square-code': '<path d="M5.5 5h13A1.75 1.75 0 0 1 20.25 6.75v9A1.75 1.75 0 0 1 18.5 17.5H9.5l-4.75 3v-3H5.5A1.75 1.75 0 0 1 3.75 15.75v-9A1.75 1.75 0 0 1 5.5 5zM10 9.5l-2 1.75L10 13M14 9.5l2 1.75L14 13"/>',
    'file-text': '<path d="M6.5 4h7.5l4 4v11.5A1.75 1.75 0 0 1 16.25 21H6.5a1.75 1.75 0 0 1-1.75-1.75V5.75A1.75 1.75 0 0 1 6.5 4z"/><path d="M14 4v4h4M8.5 12h7M8.5 15.5h5"/>',
    'file-code': '<path d="M6.5 4h7.5l4 4v11.5A1.75 1.75 0 0 1 16.25 21H6.5a1.75 1.75 0 0 1-1.75-1.75V5.75A1.75 1.75 0 0 1 6.5 4z"/><path d="M10 12.5l-2 2 2 2M14 12.5l2 2-2 2"/>',
    'file-diff': '<path d="M6.5 4h7.5l4 4v11.5A1.75 1.75 0 0 1 16.25 21H6.5a1.75 1.75 0 0 1-1.75-1.75V5.75A1.75 1.75 0 0 1 6.5 4z"/><path d="M12 10.5v4M10 12.5h4M10 17h4"/>',
    'file-plus': '<path d="M6.5 4h7.5l4 4v11.5A1.75 1.75 0 0 1 16.25 21H6.5a1.75 1.75 0 0 1-1.75-1.75V5.75A1.75 1.75 0 0 1 6.5 4z"/><path d="M12 11v5M9.5 13.5h5"/>',
    'folder-open': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h6.5a1.5 1.5 0 0 1 1.5 1.5v1.5H5.75l-2 7.5V7z"/><path d="M5.75 10.25h14.5l-1.75 7.5a1.5 1.5 0 0 1-1.45 1.25H5.5a1.5 1.5 0 0 1-1.45-1.85l1.7-6.9z"/>',
    'folder-plus': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h7A1.75 1.75 0 0 1 20.25 9v8.25A1.75 1.75 0 0 1 18.5 19h-13a1.75 1.75 0 0 1-1.75-1.75V7z"/><path d="M12 10.5v5M9.5 13h5"/>',
    'folder-tree': '<path d="M5 4v14h4M5 10h4"/><rect x="11" y="7" width="8.5" height="5.5" rx="1.5"/><rect x="11" y="15" width="8.5" height="5" rx="1.5"/>',
    'folder-git-2': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h7A1.75 1.75 0 0 1 20.25 9v8.25A1.75 1.75 0 0 1 18.5 19h-13a1.75 1.75 0 0 1-1.75-1.75V7z"/><circle cx="12" cy="13" r="2"/>',
    'folder-input': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h7A1.75 1.75 0 0 1 20.25 9v8.25A1.75 1.75 0 0 1 18.5 19h-13a1.75 1.75 0 0 1-1.75-1.75V7z"/><path d="M9.5 13h5M12.5 10.75L14.75 13l-2.25 2.25"/>',
    'folder-search': '<path d="M3.75 7A1.75 1.75 0 0 1 5.5 5.25h4.2l1.8 2h7A1.75 1.75 0 0 1 20.25 9v8.25A1.75 1.75 0 0 1 18.5 19h-13a1.75 1.75 0 0 1-1.75-1.75V7z"/><circle cx="12" cy="13" r="2.25"/>',
    'git-branch': '<circle cx="7" cy="6.5" r="2.25"/><circle cx="17" cy="8.5" r="2.25"/><circle cx="7" cy="17.5" r="2.25"/><path d="M7 8.75v6.5M17 10.75c0 3.25-3 4.5-10 4.5"/>',
    'git-fork': '<circle cx="7" cy="6.5" r="2.25"/><circle cx="17" cy="6.5" r="2.25"/><circle cx="12" cy="17.5" r="2.25"/><path d="M7 8.75v1.75a2.5 2.5 0 0 0 2.5 2.5h5a2.5 2.5 0 0 0 2.5-2.5V8.75M12 13v2.25"/>',
    'git-commit': '<circle cx="12" cy="12" r="3"/><path d="M4 12h5M15 12h5"/>',
    'server': '<rect x="4" y="4.5" width="16" height="6" rx="2"/><rect x="4" y="13.5" width="16" height="6" rx="2"/><path d="M7.5 7.5h.01M7.5 16.5h.01"/>',
    'network': '<rect x="9.5" y="4" width="5" height="4.5" rx="1.25"/><rect x="4" y="15.5" width="5" height="4.5" rx="1.25"/><rect x="15" y="15.5" width="5" height="4.5" rx="1.25"/><path d="M12 8.5v3.5M6.5 15.5V12h11v3.5"/>',
    'smartphone': '<rect x="6.75" y="3.75" width="10.5" height="16.5" rx="2.5"/><path d="M11 17.25h2"/>',
    'split': '<path d="M12 20v-7.5l-5.5-5.5M12 12.5l5.5-5.5M6.5 11V7h4M17.5 11V7h-4"/>',
    'paperclip': '<path d="M19.5 10.5l-7.5 7.5a4.25 4.25 0 0 1-6-6l8-8a2.75 2.75 0 0 1 3.9 3.9l-7.75 7.75a1.25 1.25 0 0 1-1.75-1.75l6.75-6.75"/>',
    'external-link': '<path d="M14.5 4.5h5v5M19.5 4.5L11 13M18.5 13.5v4.75A1.75 1.75 0 0 1 16.75 20H5.75A1.75 1.75 0 0 1 4 18.25V7.25A1.75 1.75 0 0 1 5.75 5.5H10.5"/>',
    'download': '<path d="M12 4.5v10.5M8 11.5l4 4 4-4M4.75 18.5h14.5"/>',
    'download-cloud': '<path d="M8 17H6.5a3.75 3.75 0 0 1-.5-7.45A5.25 5.25 0 0 1 16.25 8.5a3.5 3.5 0 0 1 1.25 6.75M12 12v7.5M9.25 16.75L12 19.5l2.75-2.75"/>',
    'maximize-2': '<path d="M14.5 4.5h5v5M19.5 4.5L13.5 10.5M9.5 19.5h-5v-5M4.5 19.5l6-6"/>',
    'minimize-2': '<path d="M19.5 9.5h-5v-5M14.5 9.5l5-5M4.5 14.5h5v5M9.5 14.5l-5 5"/>',
    'loader-2': '<path d="M12 4a8 8 0 1 1-8 8"/>',
    'edit-2': '<path d="M15.75 5.25l3 3L8.5 18.5 4.5 19.5l1-4L15.75 5.25z"/>',
    'edit-3': '<path d="M12 19.5h7.5M15.75 5.25l3 3L8.5 18.5 4.5 19.5l1-4L15.75 5.25z"/>',
    'eye': '<path d="M3.5 12s3.5-5.75 8.5-5.75S20.5 12 20.5 12s-3.5 5.75-8.5 5.75S3.5 12 3.5 12z"/><circle cx="12" cy="12" r="2.25"/>',
    'eye-off': '<path d="M4 4l16 16M10.5 10.65a2.25 2.25 0 0 0 2.85 2.85M9.5 6.5A8.8 8.8 0 0 1 12 6.25c5 0 8.5 5.75 8.5 5.75a13.4 13.4 0 0 1-2.5 3.1M6.6 8.3A13.6 13.6 0 0 0 3.5 12s3.5 5.75 8.5 5.75c1.2 0 2.3-.25 3.3-.65"/>',
    'help-circle': '<circle cx="12" cy="12" r="8.25"/><path d="M9.75 9.5a2.25 2.25 0 0 1 4.25 1c0 1.5-2 1.75-2 3M12 16.5h.01"/>',
    'history': '<path d="M4.75 12a7.25 7.25 0 1 0 2-5M4.75 4.75v3.75h3.75M12 8.25V12l2.75 1.75"/>',
    'info': '<circle cx="12" cy="12" r="8.25"/><path d="M12 11.25v4.5M12 8.25h.01"/>',
    'list': '<path d="M8.5 6.5h11M8.5 12h11M8.5 17.5h11M4.75 6.5h.01M4.75 12h.01M4.75 17.5h.01"/>',
    'lock': '<rect x="5.25" y="10.5" width="13.5" height="9.25" rx="2.25"/><path d="M8.25 10.5V7.75a3.75 3.75 0 0 1 7.5 0v2.75"/>',
    'map': '<path d="M4 6.25l5.25-2 5.5 2 5.25-2v13.5l-5.25 2-5.5-2-5.25 2V6.25zM9.25 4.25v13.5M14.75 6.25v13.5"/>',
    'menu': '<path d="M4.5 7h15M4.5 12h15M4.5 17h15"/>',
    'pie-chart': '<path d="M12 4a8 8 0 1 0 8 8h-8V4z"/><path d="M15 4.75A8 8 0 0 1 19.25 9H15V4.75z"/>',
    'bar-chart-3': '<path d="M4.5 19.5h15M7.5 16v-5M12 16V7M16.5 16v-3"/>',
    'compass': '<circle cx="12" cy="12" r="8.25"/><polygon points="15 9 13.25 13.25 9 15 10.75 10.75 15 9"/>',
    'atom': '<circle cx="12" cy="12" r="1.5"/><ellipse cx="12" cy="12" rx="8.5" ry="3.5" transform="rotate(45 12 12)"/><ellipse cx="12" cy="12" rx="8.5" ry="3.5" transform="rotate(-45 12 12)"/>',
    'at-sign': '<circle cx="12" cy="12" r="3.25"/><path d="M15.25 12v1a2.5 2.5 0 0 0 5 0v-1a8.25 8.25 0 1 0-3.25 6.5"/>',
    'dollar-sign': '<path d="M12 4v16M15.5 7.5a3 3 0 0 0-3-2h-1.5a2.5 2.5 0 0 0 0 5h2a2.5 2.5 0 0 1 0 5h-2a3 3 0 0 1-3-2"/>',
    'github': '<path d="M9.5 19c-3.5 1.1-3.5-1.75-5-2.25M14.5 20.25v-3.2a2.8 2.8 0 0 0-.8-2.15c2.6-.3 5.3-1.25 5.3-5.7a4.5 4.5 0 0 0-1.2-3.1 4.1 4.1 0 0 0-.1-3.1s-1-.3-3.2 1.2a11 11 0 0 0-5.8 0C6.5 2.7 5.5 3 5.5 3a4.1 4.1 0 0 0-.1 3.1 4.5 4.5 0 0 0-1.2 3.1c0 4.45 2.7 5.4 5.3 5.7a2.8 2.8 0 0 0-.8 2.15v3.2"/>',
    'plus-circle': '<circle cx="12" cy="12" r="8.25"/><path d="M12 8.5v7M8.5 12h7"/>',
    'scan': '<path d="M4.5 8.5V6.25A1.75 1.75 0 0 1 6.25 4.5H8.5M15.5 4.5h2.25A1.75 1.75 0 0 1 19.5 6.25V8.5M19.5 15.5v2.25a1.75 1.75 0 0 1-1.75 1.75H15.5M8.5 19.5H6.25a1.75 1.75 0 0 1-1.75-1.75V15.5"/>',
    'scissors': '<circle cx="7" cy="7.5" r="2.25"/><circle cx="7" cy="16.5" r="2.25"/><path d="M18.5 6L8.75 15M8.75 9L18.5 18"/>',
    'code-2': '<path d="M8.5 8L4.5 12l4 4M15.5 8l4 4-4 4M13.25 6.5l-2.5 11"/>',
    'layout': '<rect x="4" y="4.5" width="16" height="15" rx="2.25"/><path d="M4 9.5h16M9.5 9.5v10"/>'
  };

  function applyCeramicIcons(root) {
    const scope = root || document;
    scope.querySelectorAll('i[data-lucide]').forEach((el) => {
      const name = el.getAttribute('data-lucide');
      const inner = CERAMIC_PATHS[name];
      if (!inner) return;
      const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.setAttribute('viewBox', '0 0 24 24');
      svg.setAttribute('aria-hidden', 'true');
      svg.setAttribute('data-ceramic-icon', name);
      const cls = (el.getAttribute('class') || '').trim();
      svg.setAttribute('class', cls ? ('c-ico ' + cls) : 'c-ico w-4 h-4');
      svg.innerHTML = inner;
      el.replaceWith(svg);
    });
  }

  window.renderCeramicIcons = applyCeramicIcons;

  // Pack 04 · Sculpted Matte Ceramic Dialog Sheets (replaces all native browser confirm/prompt/alert)
  function openCeramicDialog({ title = 'Confirm', message = '', isPrompt = false, defaultValue = '', confirmText = 'Confirm', cancelText = 'Cancel', danger = false }) {
    return new Promise((resolve) => {
      const existing = document.getElementById('unjess-ceramic-dialog-backdrop');
      if (existing) existing.remove();

      const backdrop = document.createElement('div');
      backdrop.id = 'unjess-ceramic-dialog-backdrop';
      backdrop.style.cssText = 'position:fixed;inset:0;z-index:100000;background:rgba(0,0,0,0.52);display:flex;align-items:center;justify-content:center;padding:20px;';

      const sheet = document.createElement('div');
      sheet.style.cssText = 'width:100%;max-width:420px;background:var(--pad);color:var(--fg);border-radius:22px;padding:22px;box-shadow:var(--raise);font-family:Inter,-apple-system,sans-serif;display:flex;flex-direction:column;gap:14px;';

      const titleEl = document.createElement('div');
      titleEl.style.cssText = 'font-size:15px;font-weight:600;letter-spacing:-0.015em;color:var(--fg);';
      titleEl.textContent = title;

      const msgEl = document.createElement('div');
      msgEl.style.cssText = 'font-size:13px;line-height:1.5;color:var(--fg-secondary);';
      msgEl.textContent = message;

      sheet.appendChild(titleEl);
      sheet.appendChild(msgEl);

      let inputEl = null;
      if (isPrompt) {
        inputEl = document.createElement('input');
        inputEl.type = 'text';
        inputEl.value = defaultValue || '';
        inputEl.style.cssText = 'width:100%;background:var(--well);color:var(--fg);border:0;border-radius:13px;padding:10px 14px;box-shadow:var(--recess);font-size:13px;outline:none;';
        sheet.appendChild(inputEl);
      }

      const actions = document.createElement('div');
      actions.style.cssText = 'display:flex;justify-content:flex-end;gap:8px;margin-top:4px;';

      const cancelBtn = document.createElement('button');
      cancelBtn.type = 'button';
      cancelBtn.textContent = cancelText;
      cancelBtn.style.cssText = 'border:0;border-radius:11px;padding:8px 15px;background:transparent;color:var(--fg-secondary);font-size:12.5px;font-weight:500;cursor:pointer;';
      cancelBtn.onmouseenter = () => { cancelBtn.style.background = 'var(--well)'; cancelBtn.style.color = 'var(--fg)'; };
      cancelBtn.onmouseleave = () => { cancelBtn.style.background = 'transparent'; cancelBtn.style.color = 'var(--fg-secondary)'; };

      const okBtn = document.createElement('button');
      okBtn.type = 'button';
      okBtn.textContent = confirmText;
      okBtn.style.cssText = danger
        ? 'border:0;border-radius:11px;padding:8px 16px;background:var(--danger-bg);color:var(--danger-fg);box-shadow:var(--raise-sm);font-size:12.5px;font-weight:600;cursor:pointer;'
        : 'border:0;border-radius:11px;padding:8px 16px;background:var(--primary-bg);color:var(--primary-fg);box-shadow:var(--primary-raise);font-size:12.5px;font-weight:600;cursor:pointer;';

      actions.appendChild(cancelBtn);
      actions.appendChild(okBtn);
      sheet.appendChild(actions);
      backdrop.appendChild(sheet);
      document.body.appendChild(backdrop);

      const cleanup = (val) => {
        document.removeEventListener('keydown', onKey);
        backdrop.remove();
        resolve(val);
      };

      const onKey = (e) => {
        if (e.key === 'Escape') cleanup(isPrompt ? null : false);
        if (e.key === 'Enter') cleanup(isPrompt ? inputEl.value : true);
      };

      cancelBtn.onclick = () => cleanup(isPrompt ? null : false);
      okBtn.onclick = () => cleanup(isPrompt ? inputEl.value : true);
      backdrop.onclick = (e) => { if (e.target === backdrop) cleanup(isPrompt ? null : false); };
      document.addEventListener('keydown', onKey);

      if (inputEl) {
        inputEl.focus();
        inputEl.select();
      } else {
        okBtn.focus();
      }
    });
  }

  window.ceramicConfirm = (message, opts = {}) => openCeramicDialog({ ...opts, message, isPrompt: false });
  window.ceramicPrompt = (message, defaultValue = '', opts = {}) => openCeramicDialog({ ...opts, message, defaultValue, isPrompt: true });
  // Route any remaining window.alert() cleanly to ceramic toast so native OS alert popups never appear
  window.alert = (msg) => {
    if (typeof showToast === 'function') showToast(String(msg || ''), 'info');
  };

  // Wrap lucide.createIcons so all dynamic renders automatically get Pack 04 Matte Ceramic SVGs
  if (window.lucide && typeof window.lucide.createIcons === 'function') {
    const origCreate = window.lucide.createIcons.bind(window.lucide);
    window.lucide.createIcons = function (opts) {
      applyCeramicIcons(document);
      try { origCreate(opts); } catch (_) {}
    };
  }

  // Theme helper: toggle Basalt Dark <-> Porcelain Light
  window.setUnjessCeramicTheme = function (mode) {
    const html = document.documentElement;
    const isLight = mode === 'light';
    if (isLight) {
      html.classList.remove('dark');
      html.classList.add('light');
    } else {
      html.classList.remove('light');
      html.classList.add('dark');
    }
    const bDark = document.getElementById('btn-theme-basalt');
    const bLight = document.getElementById('btn-theme-porcelain');
    if (bDark && bLight) {
      bDark.style.background = isLight ? 'transparent' : 'var(--pad)';
      bDark.style.boxShadow = isLight ? 'none' : 'var(--raise-sm)';
      bDark.style.color = isLight ? 'var(--fg-secondary)' : 'var(--fg)';
      bLight.style.background = isLight ? 'var(--pad)' : 'transparent';
      bLight.style.boxShadow = isLight ? 'var(--raise-sm)' : 'none';
      bLight.style.color = isLight ? 'var(--fg)' : 'var(--fg-secondary)';
    }
    try { localStorage.setItem('unjess_ceramic_theme', mode); } catch (_) {}
  };

  const savedTheme = (() => { try { return localStorage.getItem('unjess_ceramic_theme'); } catch (_) { return null; } })();
  window.setUnjessCeramicTheme(savedTheme === 'light' ? 'light' : 'dark');

  document.addEventListener('DOMContentLoaded', () => {
    applyCeramicIcons(document);
    // Observe dynamic DOM updates for any newly inserted icons
    const obs = new MutationObserver(() => applyCeramicIcons(document));
    obs.observe(document.body, { childList: true, subtree: true });
  });
})();
