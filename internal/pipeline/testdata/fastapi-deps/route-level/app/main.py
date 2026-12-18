from typing import Annotated

from fastapi import Depends, FastAPI

from .deps import get_db, verify_token

app = FastAPI()
DB = Annotated[object, Depends(get_db)]


@app.get(
    "/guarded",
    dependencies=[
        Depends(verify_token),
    ],
)
async def guarded():
    return {}


@app.get("/open")
async def open_route(db: DB):
    return {}
