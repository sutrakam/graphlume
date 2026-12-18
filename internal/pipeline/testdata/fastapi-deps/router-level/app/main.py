from fastapi import Depends, FastAPI

from . import admin, items, public
from .deps import audit, rate_limit, verify_key

app = FastAPI(dependencies=[Depends(audit)])

app.include_router(items.router)
app.include_router(
    admin.router,
    prefix="/admin",
    dependencies=[Depends(verify_key), Depends(rate_limit)],
)
app.include_router(public.router)


@app.get("/")
async def root():
    return {}
