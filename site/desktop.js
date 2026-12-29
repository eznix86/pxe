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
