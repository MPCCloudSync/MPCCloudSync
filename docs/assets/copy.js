// A Copy button on every command box.
document.querySelectorAll('pre:not(.out)').forEach(function (pre) {
  var b = document.createElement('button');
  b.type = 'button'; b.className = 'copy'; b.textContent = 'Copy';
  b.setAttribute('aria-label', 'Copy this command');
  b.addEventListener('click', function () {
    var text = (pre.querySelector('code') || pre).innerText.replace(/\n+$/, '');
    var done = function () { b.textContent = 'Copied'; setTimeout(function () { b.textContent = 'Copy'; }, 1500); };
    var fallback = function () {
      var t = document.createElement('textarea'); t.value = text; t.style.position = 'fixed'; t.style.opacity = '0';
      document.body.appendChild(t); t.select();
      try { document.execCommand('copy'); done(); } catch (e) { b.textContent = 'Select and copy'; }
      document.body.removeChild(t);
    };
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done, fallback); else fallback();
  });
  pre.appendChild(b);
});
// The manual's choices, such as an SD card or the internet, are closed until someone selects one. A link to a place in
// one opens it. A link to start-x goes to Before you install, and opens x.
function openPlace() {
  var id = decodeURIComponent(location.hash.slice(1)), at = id && document.getElementById(id), opened = false;
  if (!at) return;
  for (var e = id.indexOf('start-') ? at : document.getElementById(id.slice(6)); e; e = e.parentElement) {
    if (e.tagName === 'DETAILS' && !e.open) { e.open = true; opened = true; }
  }
  if (opened) at.scrollIntoView();
}
openPlace();
addEventListener('hashchange', openPlace);
document.addEventListener('click', function (ev) { // the same link again, after someone closed it
  var a = ev.target.closest && ev.target.closest('a[href*="#"]');
  if (a && a.href === location.href) openPlace();
});
