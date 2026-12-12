class Repo:  # def py.Repo
    def get(self, key):  # def py.Repo.get
        return key

    def close(self):  # def py.Repo.close
        return None


def normalize(text):  # def py.normalize
    return text.strip()


class Printer:  # def py.Printer
    # A method that wraps the builtin of the same name.
    def print(self, value):  # def py.Printer.print
        print(value)  # cap print -> py.Printer.print
