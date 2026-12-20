// Recognize only literal test invocations. Keep all options in the original command
// for retry identity, even when an option only changes logging.
const mavenFlags = new Set(['-B', '--batch-mode', '-q', '--quiet', '-ntp', '--no-transfer-progress']);
const gradleFlags = new Set(['--no-daemon', '--console=plain', '--rerun-tasks', '--stacktrace', '--info']);
const gradleTarget = /^:?(?:[a-zA-Z0-9_][a-zA-Z0-9_-]*:)*test$/;
const className = /^[a-zA-Z_]\w*(?:\.[a-zA-Z_]\w*)*$/;

export function jvmCommand(command) {
  const [exe, ...args] = command.split(' ');
  const maven = ['mvn', 'mvnw', './mvnw'].includes(exe);
  if (!maven && !['gradle', 'gradlew', './gradlew'].includes(exe)) return;
  const flags = maven ? mavenFlags : gradleFlags;
  let clean = false, target, run;
  for (let i = 0; i < args.length; i++) {
    const token = args[i];
    if (flags.has(token)) continue;
    if (!clean && !target && token === 'clean') clean = true;
    else if (!target && (maven ? ['test', 'verify'].includes(token) : gradleTarget.test(token))) target = token;
    else if (maven && !run && token.startsWith('-Dtest=')) {
      run = token.slice(7);
      const parts = run.split('#');
      if (!className.test(parts[0]) || parts.length > 2 ||
          (parts.length === 2 && !/^[a-zA-Z_]\w*$/.test(parts[1]))) return;
    } else if (!maven && target && !run && (token === '--tests' || token.startsWith('--tests='))) {
      run = token === '--tests' ? args[++i] : token.slice(8);
      if (!run || !className.test(run)) return;
    } else return;
  }
  if (target) return {runner:maven ? 'Maven' : 'Gradle', target, run};
}

function mavenEvidence(line) {
  if (/^\[ERROR\]|^(?:\[INFO\] )?BUILD FAILURE\b|<<< (?:ERROR|FAILURE)!|There are test failures\./.test(line)) return 'failed';
  const message = line.replace(/^\[(?:INFO|WARNING)\] +/, '');
  if (/^(?:No tests to run|Tests are skipped)\.?$/.test(message)) return 'noTests';
  if (!message.startsWith('Tests run:')) return;
  const match = /^Tests run: (\d{1,9}), Failures: (\d{1,9}), Errors: (\d{1,9}), Skipped: (\d{1,9})(.*)$/.exec(message);
  if (!match) return 'ambiguous';
  const [,total,failed,errors,skipped,suffix] = match;
  if (+failed || +errors) return 'failed';
  if (+skipped > +total) return 'ambiguous';
  // Surefire emits both per-class timing lines and an aggregate. Only count
  // the aggregate. Leave unknown suffixes such as flaky retries inconclusive.
  if (suffix.startsWith(', Time elapsed: ')) return;
  if (suffix) return 'ambiguous';
  return +total > +skipped ? 'ok' : 'noTests';
}

function gradleEvidence(line, task) {
  if (/^(?:FAILURE:|BUILD FAILED\b|Execution failed for task|There were failing tests)| FAILED$/.test(line)) return 'failed';
  if (task && /^[\w.$]+ > .+ PASSED$/.test(line)) {
    if (task.summary) return 'ambiguous';
    task.passed = true;
    return 'ok';
  }
  if (task && /^[\w.$]+ > .+ SKIPPED$/.test(line)) return 'noTests';
  if (!/^\d+ tests? completed\b/.test(line)) return;
  const match = /^(\d{1,9}) tests? completed(?:, (\d{1,9}) failed)?(?:, (\d{1,9}) skipped)?$/.exec(line);
  if (!match) return 'ambiguous';
  const [,total,failed = 0,skipped = 0] = match;
  if (+failed) return 'failed';
  if (!task) return;
  if (task.summary || +skipped > +total || (task.passed && +total === +skipped)) return 'ambiguous';
  task.summary = true;
  return +total > +skipped ? 'ok' : 'noTests';
}

// Native tool success is checked separately. A build banner or an executed
// Gradle task does not establish that any test ran.
export function jvmSummary(text, runner, target = 'test') {
  const lines = {ok:0,cached:0,noFiles:0,noTests:0,failed:0};
  const seen = new Set();
  let task, ambiguous = false;
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.replace(/\x1b\[[0-9;]*m/g, '').trimEnd();
    if (runner === 'Gradle' && line.startsWith('> Task ')) {
      // A cached result in one project cannot borrow a passing event from
      // a sibling project. Require a matching task for all positive events.
      task = undefined;
      const [,path,status = ''] = /^> Task :(\S+)(?: (.*))?$/.exec(line) || [];
      if (status === 'FAILED') lines.failed++;
      if (!path || !(target === 'test' ? gradleTarget.test(path) : path === target.replace(/^:/, ''))) continue;
      if (seen.has(path)) ambiguous = true;
      seen.add(path);
      if (!status) task = {};
      else if (status === 'UP-TO-DATE' || status === 'FROM-CACHE') lines.cached++;
      else if (status === 'NO-SOURCE') lines.noFiles++;
      else if (status === 'SKIPPED') lines.noTests++;
      continue;
    }
    const evidence = runner === 'Maven' ? mavenEvidence(line) : gradleEvidence(line,task);
    if (evidence === 'ambiguous') ambiguous = true;
    else if (evidence) lines[evidence]++;
  }
  return {lines, failureMarker:ambiguous || lines.failed > 0};
}
