from textkit import normalize


def summary(rows, readers):
    seen = {}
    seen.get("a")  # cap get -> py.Repo.get
    [r.close() for r in readers]  # cap close -> py.Repo.close
    return normalize(rows)  # cap normalize -> py.normalize
