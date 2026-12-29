const find = (id) => document.getElementById(id);
document.documentElement.classList.add("js");

for (const section of document.querySelectorAll("[data-window]")) {
  const name = section.dataset.window;
  const task = document.createElement("button");
  task.type = "button";
  task.className = "button shown";
  task.title = name;
  task.innerHTML = `<svg aria-hidden="true"><use href="#${section.dataset.icon}"/></svg><span>${name}</span>`;
  find("tasks").append(task);

  for (const button of section.querySelectorAll("[data-hide]")) {
    button.addEventListener("click", () => {
      section.hidden = true;
      task.classList.remove("shown");
      task.focus();
    });
  }
  task.addEventListener("click", () => {
    section.hidden = false;
    task.classList.add("shown");
    section.scrollIntoView({ block: "nearest" });
  });
}

const start = document.querySelector(".start");
document.addEventListener("click", (event) => {
  if (!start.contains(event.target)) start.open = false;
});
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape" || !start.open) return;
  start.open = false;
  start.querySelector("summary").focus();
});

const clock = find("clock");
function tick() {
  clock.textContent = new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
}
tick();
setInterval(tick, 10_000);

const copy = find("copy");
let restore;
copy.addEventListener("click", async () => {
  const command = find("command");
  let label = "Copied";
  try {
    await navigator.clipboard.writeText(command.textContent);
  } catch {
    getSelection().selectAllChildren(command);
    label = "Selected";
  }
  copy.textContent = label;
  find("copy-status").textContent = label;
  clearTimeout(restore);
  restore = setTimeout(() => {
    copy.textContent = "Copy";
    find("copy-status").textContent = "";
  }, 2000);
});

const steps = document.querySelectorAll("[data-step]");
const installer = find("installer");
const progress = find("progress");
const sent = { installer: installer.innerHTML, progress: progress.innerHTML };
const stillness = matchMedia("(prefers-reduced-motion: reduce)");
let timers = [];

function reveal(step) {
  for (const line of steps) line.classList.toggle("waiting", Number(line.dataset.step) > step);
}

function download(percent) {
  const filled = Math.floor((percent * 12) / 100);
  installer.innerHTML = `   ├─ <i>●</i> installer   <i>${"█".repeat(filled)}</i>${"░".repeat(12 - filled)} ${String(percent).padStart(3)}%`;
  progress.textContent = `   │    ${((40.7 * percent) / 100).toFixed(1)} of 40.7 MB`;
}

function finish() {
  timers.forEach(clearTimeout);
  timers = [];
  installer.innerHTML = sent.installer;
  progress.innerHTML = sent.progress;
  reveal(Infinity);
}

function play() {
  finish();
  if (stillness.matches) return;
  reveal(0);
  let at = 0;
  const after = (delay, act) => timers.push(setTimeout(act, (at += delay)));
  for (const step of [1, 2, 3, 4]) after(700, () => reveal(step));
  after(700, () => {
    download(0);
    reveal(5);
  });
  for (let percent = 5; percent <= 100; percent += 5) after(180, () => download(percent));
  after(500, finish);
}

find("replay").addEventListener("click", play);
stillness.addEventListener("change", () => {
  find("replay").hidden = stillness.matches;
  finish();
});
find("replay").hidden = stillness.matches;
play();
