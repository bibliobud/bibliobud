// Barcode scanning for the scan page. It uses the browser's
// BarcodeDetector with the camera. Where that's missing (Safari, Firefox,
// or a page served over plain HTTP, where browsers withhold the camera)
// the page keeps working as a typed-ISBN form.
(function () {
  "use strict";

  var scanner = document.getElementById("scanner");
  var startBtn = document.getElementById("scan-start");
  var stopBtn = document.getElementById("scan-stop");
  var video = document.getElementById("scan-video");
  var status = document.getElementById("scan-status");
  var form = document.getElementById("scan-form");
  var input = document.getElementById("isbn");
  if (!scanner || !form || !input) {
    return;
  }

  if (!window.isSecureContext) {
    status.textContent = "The camera needs this site to be opened over HTTPS (or on localhost). Type the ISBN instead.";
    return;
  }
  if (!("BarcodeDetector" in window) || !navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    status.textContent = "This browser can't read barcodes. Type the ISBN instead.";
    return;
  }

  var detector = null;
  var stream = null;
  var timer = null;

  // ISBN barcodes are EAN-13 starting with 978 or 979.
  function isISBN(code) {
    return /^97[89]\d{10}$/.test(code);
  }

  function stop() {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
    if (stream) {
      stream.getTracks().forEach(function (t) { t.stop(); });
      stream = null;
    }
    video.srcObject = null;
    video.hidden = true;
    stopBtn.hidden = true;
    startBtn.hidden = false;
  }

  function scan() {
    timer = null;
    if (!stream) {
      return;
    }
    detector.detect(video).then(function (codes) {
      for (var i = 0; i < codes.length; i++) {
        if (isISBN(codes[i].rawValue)) {
          stop();
          input.value = codes[i].rawValue;
          status.textContent = "Found " + codes[i].rawValue + ". Looking it up…";
          if (form.requestSubmit) {
            form.requestSubmit();
          } else {
            form.submit();
          }
          return;
        }
      }
      timer = setTimeout(scan, 200);
    }, function () {
      timer = setTimeout(scan, 500);
    });
  }

  startBtn.addEventListener("click", function () {
    status.textContent = "Starting the camera…";
    navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" }, audio: false })
      .then(function (s) {
        stream = s;
        video.srcObject = s;
        video.hidden = false;
        startBtn.hidden = true;
        stopBtn.hidden = false;
        return video.play();
      })
      .then(function () {
        status.textContent = "Hold the barcode steady in view.";
        scan();
      })
      .catch(function (err) {
        stop();
        status.textContent = "Couldn't use the camera (" + err.name + "). Type the ISBN instead.";
      });
  });
  stopBtn.addEventListener("click", function () {
    stop();
    status.textContent = "";
  });
  // Release the camera when leaving the page.
  window.addEventListener("pagehide", stop);
  // Coming back from the back/forward cache: drop a stale "Looking it up".
  window.addEventListener("pageshow", function (e) {
    if (e.persisted) {
      status.textContent = "";
    }
  });

  BarcodeDetector.getSupportedFormats().then(function (formats) {
    if (formats.indexOf("ean_13") === -1) {
      status.textContent = "This browser can't read book barcodes. Type the ISBN instead.";
      return;
    }
    detector = new BarcodeDetector({ formats: ["ean_13"] });
    scanner.hidden = false;
  }, function () {
    status.textContent = "This browser can't read barcodes. Type the ISBN instead.";
  });
})();
