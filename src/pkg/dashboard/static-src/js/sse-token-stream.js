    // ── Live updates for a page signed in with the dashboard token ─────
    // EventSource cannot send a header, and a page that holds only the
    // dashboard token has no session cookie, so the hive refused its stream
    // with a 401 every three seconds (hivecommons/hive#29663). The token must
    // not go into the URL, where logs and browser history would keep it, so
    // this reads the same stream with fetch, which core.js gives the header.
    //
    // It offers the part of EventSource that connect() uses: onopen,
    // onmessage, onerror, addEventListener and close. Like a refused
    // EventSource it reports one error and stops; connect() does the retries.
    function openTokenEventStream(url) {
      const listeners = {};
      const abort = new AbortController();
      let closed = false;
      const source = {
        onopen: null, onmessage: null, onerror: null,
        addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
        close() { closed = true; abort.abort(); },
      };
      function emit(type, data) {
        for (const fn of [source['on' + type]].concat(listeners[type] || [])) {
          if (closed || !fn) continue;
          // One listener that throws must not end the stream.
          try { fn({ type: type, data: data }); } catch (err) { console.error('SSE ' + type + ' listener error:', err); }
        }
      }
      let type = '', data = [];
      function readLine(line) {
        if (line.endsWith('\r')) line = line.slice(0, -1);
        if (!line) {
          if (data.length) emit(type || 'message', data.join('\n'));
          type = '';
          data = [];
          return;
        }
        const colon = line.indexOf(':');
        const field = colon < 0 ? line : line.slice(0, colon);
        const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
        if (field === 'event') type = value;
        else if (field === 'data') data.push(value);
      }
      async function read() {
        const res = await fetch(url, {
          headers: { Accept: 'text/event-stream' },
          cache: 'no-store',
          signal: abort.signal,
          // A background retry never asks for the token or drops the stored
          // one; the page's ordinary reads do that (core.js).
          __hiveAuthRetried: true,
        });
        if (!res.ok || !/^text\/event-stream/i.test(res.headers.get('Content-Type') || '')) throw new Error('HTTP ' + res.status);
        emit('open');
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let rest = '';
        while (!closed) {
          const chunk = await reader.read();
          if (chunk.done) return;
          // Only the new text can hold the next line end: a status frame is
          // large and arrives in many chunks.
          let from = 0, scan = rest.length, end;
          rest += decoder.decode(chunk.value, { stream: true });
          while ((end = rest.indexOf('\n', scan)) >= 0) {
            readLine(rest.slice(from, end));
            from = scan = end + 1;
          }
          rest = rest.slice(from);
        }
      }
      // The server never ends the stream on purpose: an end is a lost
      // connection, as it is for EventSource. emit is silent after close().
      read().catch(() => {}).then(() => emit('error'));
      return source;
    }

