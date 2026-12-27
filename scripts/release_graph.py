"""Generate a reviewable cross-repository plan. Does not dispatch or deploy."""

import json
import re
import sys


def graph(request):
    projects = set(request)
    if projects == {"policy"}:
        if type(request["policy"]) is not int or request["policy"] < 1:
            raise ValueError("Expected current policy version")
        return {
            "policy": {
                "version": request["policy"],
                "lock": "gallery-production",
                "needs": [],
            },
            "smoke": {"needs": ["policy"]},
        }
    if not projects or not projects <= {"gallery", "notes", "ios"}:
        raise ValueError("Specify the affected projects or a policy-only change")
    jobs = {}
    ready = []
    for project, sha in sorted(request.items()):
        if not isinstance(sha, str) or not re.fullmatch("[a-f0-9]{40}", sha):
            raise ValueError("Pin each source revision")
        check = project + ".check"
        jobs[check] = {
            "sha": sha,
            "needs": [],
            "lock": "xcode" if project == "ios" else project + "-ci",
        }
        if project == "ios":
            jobs["ios.prepare"] = {"needs": [check], "lock": "xcode"}
            ready.append("ios.prepare")
            continue
        build = project + ".images"
        deploy = project + ".activate"
        jobs[build] = {"needs": [check], "lock": "docker:<selected-host>"}
        jobs[deploy] = {
            "needs": [build, "compatibility"],
            "lock": project + "-production",
        }
        ready.append(deploy)
    jobs["compatibility"] = {
        "needs": [p + ".check" for p in sorted(projects) if p != "ios"]
    }
    jobs["smoke"] = {"needs": ready + ["compatibility"]}
    if "ios" in projects:
        jobs["ios.install"] = {"needs": ["smoke"], "lock": "iphone"}
    return jobs


if __name__ == "__main__":
    print(json.dumps(graph(json.load(sys.stdin)), indent=2))
