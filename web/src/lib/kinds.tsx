import {
  AtSign,
  Briefcase,
  Bitcoin,
  Car,
  FileText,
  Globe,
  GraduationCap,
  Hash,
  Heart,
  Home,
  Link2,
  MapPin,
  Network,
  Phone,
  Server,
  Users,
} from "lucide-react";
import type { ReactNode } from "react";

export const KIND_META: Record<string, { label: string; plural: string; icon: ReactNode; placeholder: string; dated?: boolean }> = {
  email: { label: "Email", plural: "Email addresses", icon: <AtSign />, placeholder: "name@example.com" },
  phone: { label: "Phone", plural: "Phone numbers", icon: <Phone />, placeholder: "+49 30 1234567" },
  username: { label: "Username", plural: "Usernames", icon: <Hash />, placeholder: "handle" },
  ip: { label: "IP address", plural: "IP addresses", icon: <Network />, placeholder: "203.0.113.7", dated: true },
  address: { label: "Address", plural: "Addresses", icon: <Home />, placeholder: "Street, City", dated: true },
  domain: { label: "Domain", plural: "Domains", icon: <Server />, placeholder: "example.com" },
  website: { label: "Website", plural: "Websites", icon: <Link2 />, placeholder: "https://…" },
  occupation: { label: "Occupation", plural: "Occupation history", icon: <Briefcase />, placeholder: "Job title at Company", dated: true },
  education: { label: "Education", plural: "Education", icon: <GraduationCap />, placeholder: "School / degree", dated: true },
  hobby: { label: "Hobby", plural: "Hobbies", icon: <Heart />, placeholder: "Climbing" },
  club: { label: "Club", plural: "Clubs", icon: <Users />, placeholder: "Club name", dated: true },
  vehicle: { label: "Vehicle", plural: "Vehicles", icon: <Car />, placeholder: "Plate or VIN" },
  crypto: { label: "Crypto wallet", plural: "Crypto wallets", icon: <Bitcoin />, placeholder: "Wallet address" },
  document: { label: "Document", plural: "Documents", icon: <FileText />, placeholder: "ID / passport number" },
  location: { label: "Location", plural: "Locations", icon: <MapPin />, placeholder: "Place frequented", dated: true },
  other: { label: "Other", plural: "Other", icon: <Globe />, placeholder: "Value" },
};

export const LOOKUP_KINDS = new Set(["email", "phone", "ip", "domain", "website", "crypto"]);

export const GENDERS = ["", "Female", "Male", "Other"];
export const CIVIL_STATUS = ["", "Single", "In a relationship", "Married", "Divorced", "Separated", "Widowed"];
