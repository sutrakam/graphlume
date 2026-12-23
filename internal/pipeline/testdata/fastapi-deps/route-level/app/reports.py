from fastapi import APIRouter

from .main import DB

router = APIRouter()


@router.get("/reports")
async def list_reports(db: DB):
    return []
