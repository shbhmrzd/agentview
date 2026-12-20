// Keep literal CLI spelling for retries. A selector is a scope hint, never a
// reliable enumeration of collected tests or proof that two runs are equal.
export function pytestCommand(command) {
  const args = command.split(' ');
  if (args[0] === 'pytest') args.shift();
  else if (/^python3?$/.test(args[0]) && args[1] === '-m' && args[2] === 'pytest') args.splice(0,3);
  else return;
  let target, run;
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (['-q','--quiet','-v','-vv','--verbose','-x','--disable-warnings','--tb=short'].includes(arg)) continue;
    if (arg === '-k' && !run) {
      run = args[++i];
      if (!run || !/^\w[\w.-]*$/.test(run)) return;
    } else {
      if (target || !/^(?:\.|(?:\.\/)?[\w][\w.-]*(?:\/[\w][\w.-]*)*\/?(?:::[a-zA-Z_]\w*)*)$/.test(arg)) return;
      target = arg;
    }
  }
  return {runner:'pytest',target:target || 'Default collection',run};
}

// Match the terminal summary, including quiet output. A progress line, test
// name, collecting-only run or skipped-only suite cannot establish a pass.
export function pytestSummary(text) {
  const lines = {ok:0,cached:0,noFiles:0,noTests:0,failed:0};
  const rows = text.replace(/\x1b\[[\d;]*m/g,'').trim().split(/\r\n?|\n/);
  let failureMarker = false, summaries = 0;
  for (const raw of rows) {
    const row = raw.trim().replace(/^=+ | =+$/g,'');
    if (/^(?:FAIL|FAILED|FAILURES|ERRORS?|INTERNALERROR|Interrupted|!+ .*Interrupt)\b/.test(row) ||
        /\b[1-9]\d* (?:failed|errors?)\b/.test(row)) failureMarker = true;
    const match = /^(.+) in \d{1,9}\.\d+s(?: \(\d+:\d\d:\d\d\))?$/.exec(row);
    if (!match || !/^(?:\d+ |no tests ran)/.test(row)) continue;
    summaries++;
    if (raw !== rows.at(-1)) failureMarker = true;
    if (match[1] === 'no tests ran') { lines.noTests++; continue; }
    const counts = new Map();
    for (const field of match[1].split(', ')) {
      const pair = /^([1-9]\d{0,8}) (passed|skipped|xfailed|xpassed|deselected|failed|errors?|warnings?)$/.exec(field);
      if (!pair || counts.has(pair[2])) { failureMarker = true; break; }
      counts.set(pair[2],Number(pair[1]));
    }
    if (counts.has('failed') || counts.has('error') || counts.has('errors')) lines.failed++;
    else if (counts.has('passed')) lines.ok++;
    else if (counts.has('skipped') || counts.has('deselected') || counts.has('xfailed')) lines.noTests++;
  }
  return {lines, failureMarker:failureMarker || summaries > 1};
}
