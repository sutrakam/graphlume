from app.database import Model, Column, db

tag_assoc = db.Table("tag_assoc", db.Column("tag", db.Integer))


class Tags(Model):
    __tablename__ = "tags"

    id = Column(db.Integer, primary_key=True)
