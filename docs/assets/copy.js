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
