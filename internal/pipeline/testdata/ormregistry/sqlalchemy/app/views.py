from .models import Tags


def get_tags():
    return [t.id for t in Tags.query.all()]


class Cache:
    __tablename__ = "not_a_table"

    def query(self, key):
        return key
