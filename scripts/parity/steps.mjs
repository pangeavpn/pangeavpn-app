// steps.mjs <query>: a preview query's click=<step>,<step> as the oracle's
// --eval. Prints the number of steps, then the JavaScript that runs them in
// the renderer, 700ms apart. A step is an id, a .class, "id .class"
// (URL-encoded), id=text to type into a field, end=<selector> to scroll
// that element to its end (no colon: the step ends up in a file name),
// scroll:<name> (the native app's alone) or _ to wait.
const m = process.argv[2].match(/(?:^|&)click=([^&]*)/);
const steps = decodeURIComponent(m[1].replace(/\+/g, " ")).split(",").filter(Boolean);
const q = JSON.stringify;
const js = steps.map((s) => {
  let body = "";
  const typed = s.match(/^([^ .=]+)=(.*)$/);
  if (s === "_" || s.startsWith("scroll:")) body = "";
  else if (s.startsWith("end=")) body = `{ const e = document.querySelector(${q(s.slice(4))}); e.scrollTop = e.scrollHeight; }`;
  else if (typed) body = `{ const e = document.getElementById(${q(typed[1])}); e.value = ${q(typed[2])}; e.dispatchEvent(new Event("input", { bubbles: true })); }`;
  else if (s.includes(" ")) body = `document.querySelector(${q("#" + s)}).click();`;
  else if (s.startsWith(".")) body = `document.querySelector(${q(s)}).click();`;
  else body = `document.getElementById(${q(s)}).click();`;
  return body + " await new Promise((r) => setTimeout(r, 700));";
});
console.log(steps.length);
console.log(js.join(" "));
