const paths = {
 shield:'M12 2 3 6v5q1 7 9 11 8-4 9-11V6Z M8 12l3 3 5-6',user:'M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M4 21q0-7 8-7t8 7',
 users:'M2 20v-1a5 5 0 0 1 5-5h3a5 5 0 0 1 5 5v1M12 7.5a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0M16 4a3.5 3.5 0 0 1 0 7M17.5 14.5q4.5 1 4.5 5.5',
 crown:'m2 6 5 4 5-7 5 7 5-4-3 11H5z M6 20h12',key:'M21 7a5 5 0 1 1-10 0 5 5 0 1 1 10 0ZM12 10 3 19v2h4v-3h3v-3l4-4',
 matrix:'M3 3h18v18H3z M9 3v18M15 3v18M3 9h18M3 15h18',
 plus:'M4 12h16M12 4v16',down:'m6 9 6 6 6-6',close:'M5 5l14 14M19 5 5 19',more:'M5 12h.1M12 12h.1M19 12h.1',
 search:'M20 20l-5-5 M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0',mail:'M2 5h20v14H2zM3 6l9 7 9-7',
 ban:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM6 6l12 12',check:'M4 12l5 5L20 6',
 copy:'M9 9h12v12H9zM15 6V3H3v12h3',reset:'M4 11a8 8 0 1 1 1 5M4 4v7h7',filter:'M3 5h18l-7 8v6l-4 2v-8z',
 trash:'M3 6h18M9 6V3h6v3m-10 0 1 15h12l1-15M10 10v7m4-7v7',
 map:'M3 5l6-3 6 3 6-3v17l-6 3-6-3-6 3z M9 2v17M15 5v17',
 grid:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
 list:'M8 5h13M8 12h13M8 19h13M3 5h1M3 12h1M3 19h1',
 back:'M19 12H5m7-7-7 7 7 7', left:'m15 6-6 6 6 6', right:'m9 6 6 6-6 6',
 edit:'m4 16 12-12 4 4L8 20H4z M14 6l4 4', eye:'M2 12Q12 -3 22 12 12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
 offeye:'M3 3l18 18M9 5a10 10 0 0 1 3-.5c6 0 10 7.5 10 7.5a24 24 0 0 1-3 3.8M6 6.5A25 25 0 0 0 2 12s4 7.5 10 7.5a11 11 0 0 0 5-1.3',
 lock:'M6 10h12v11H6z M8 10V7a4 4 0 0 1 8 0v3', dice:'m12 2 10 6v8l-10 6-10-6V8z M2 8l10 5 10-5M12 13v9M7 8h.1M17 8h.1',
 looks:'M4 20v-1a8 8 0 0 1 16 0v1z M16 8a4 4 0 1 1-8 0 4 4 0 0 1 8 0', upload:'M4 16v4h16v-4M12 16V4m-5 5 5-5 5 5',
 settings:'M4 7h16M4 17h16M8 4v6m8 4v6', logout:'M10 3H4v18h6M9 12h12m-5-5 5 5-5 5'
};

export function icon(name, size = 17) {
  const path = paths[name];
  if (!path) return "";
  return `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${path}"/></svg>`;
}

export const brand = `<svg width="26" height="26" viewBox="0 0 26 26" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M13 1 25 13 13 25 1 13Z"/><path fill="currentColor" d="M13 7 19 13 13 19 7 13Z"/></svg>ATLAS`;
