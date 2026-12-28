from pydantic import BaseModel


class PayloadModel(BaseModel):
    id: int
