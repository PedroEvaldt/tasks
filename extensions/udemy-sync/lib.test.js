// Run with: node --test extensions/udemy-sync/lib.test.js
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const L = require("./lib.js");

test("buildItems keeps order, sections and completion", () => {
  const results = [
    { _class: "chapter", id: 9, title: "Introduction" },
    { _class: "lecture", id: 1, title: "Course Introduction" },
    { _class: "lecture", id: 2, title: "Unpublished", is_published: false },
    { _class: "chapter", id: 8, title: "Core Concepts" },
    { _class: "lecture", id: 3, title: " Pods " },
    { _class: "quiz", id: 3, title: "Quick check" },
    { _class: "practice", id: 4, title: "Coding exercise" },
    { _class: "lecture", id: "x", title: "bad id" },
  ];
  const items = L.buildItems(results, { completed_lecture_ids: [3], completed_quiz_ids: [3] });
  assert.deepEqual(items, [
    { type: "lecture", id: 1, title: "Course Introduction", section: "Introduction", completed: false },
    { type: "lecture", id: 3, title: "Pods", section: "Core Concepts", completed: true },
    { type: "quiz", id: 3, title: "Quick check", section: "Core Concepts", completed: true },
  ]);
});

test("courseSlug reads the player URL", () => {
  assert.equal(L.courseSlug("/course/Certified-Kubernetes-Administrator-With-Practice-Tests/learn/lecture/1"),
    "certified-kubernetes-administrator-with-practice-tests");
  assert.equal(L.courseSlug("/home/my-courses/"), null);
});

test("nextPath stays on the same site", () => {
  const origin = "https://www.udemy.com";
  assert.equal(L.nextPath("https://www.udemy.com/api-2.0/x/?page=2", origin), "/api-2.0/x/?page=2");
  assert.equal(L.nextPath("https://evil.example/api-2.0/x/", origin), null);
  assert.equal(L.nextPath(null, origin), null);
});

test("normalizeBaseURL", () => {
  assert.equal(L.normalizeBaseURL(" https://trilhas.tail1.ts.net:8443/ "), "https://trilhas.tail1.ts.net:8443");
  assert.equal(L.normalizeBaseURL("http://proxmox:8080"), "http://proxmox:8080");
  assert.equal(L.normalizeBaseURL("ftp://x"), null);
  assert.equal(L.normalizeBaseURL("https://u:p@x.net"), null);
  assert.equal(L.normalizeBaseURL("nada"), null);
});

test("summary", () => {
  assert.equal(L.summary({ done: [], started: [], created: 0 }), "Trilhas: tudo em dia.");
  assert.equal(L.summary({ done: ["Pods"], started: ["Services"], created: 0 }),
    'Trilhas: concluiu "Pods", começou "Services".');
});
