// Conventional Commits for PR titles (knowledge rules CM1–CM3, CH9): the type list of CM2 and a 72-character header.
export default {
  extends: ["@commitlint/config-conventional"],
  rules: {
    "type-enum": [2, "always", ["feat", "fix", "perf", "refactor", "test", "docs", "build", "ci", "chore", "revert"]],
    "header-max-length": [2, "always", 72],
  },
};
