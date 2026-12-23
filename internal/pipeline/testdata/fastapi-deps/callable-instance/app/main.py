from typing import Annotated

from fastapi import Depends, FastAPI, Security

from .security import BearerScheme, HeaderScheme

bearer = BearerScheme("authorization")
header = HeaderScheme("x-key")
app = FastAPI()


async def current_user(token: Annotated[str, Depends(bearer)]):
    return {"token": token}


@app.get("/me")
async def read_me(user: Annotated[dict, Depends(current_user)]):
    return user


@app.get("/key")
async def read_key(key: str = Security(header, scopes=["read"])):
    return key
